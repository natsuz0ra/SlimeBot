package telegram

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"slimebot/internal/constants"
	"slimebot/internal/logging"
	"slimebot/internal/platforms"
	chatsvc "slimebot/internal/services/chat"
)

type Worker struct {
	adapter         *Adapter
	policy          platforms.AccessPolicy
	dedup           *platforms.Deduplicator
	bot             user
	dispatcher      *platforms.Dispatcher
	uploads         platforms.AttachmentRegistrar
	report          func(error)
	dispatchInbound func(context.Context, platforms.InboundMessage, platforms.OutboundSender) error
	dispatchSlots   chan struct{}
	dispatches      sync.WaitGroup
	cancel          context.CancelFunc
	done            chan struct{}
}

var (
	_ platforms.RuntimeAdapter   = (*Worker)(nil)
	_ platforms.ConnectionTester = (*Worker)(nil)
)

const (
	workerMaxConcurrentDispatch = 8
	workerDispatchTimeout       = 180 * time.Second
	workerMaxMediaBytes         = 10 * 1024 * 1024
	workerMaxAttachmentsPerMsg  = 5
)

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	token := platforms.ParseTelegramBotToken(raw)
	if token == "" {
		return nil, platforms.PublicConnectionError("Telegram botToken is required.")
	}
	policy, err := platforms.ParseAccessPolicy(raw)
	if err != nil {
		return nil, platforms.PublicConnectionError("Telegram access policy is invalid.")
	}
	w := &Worker{
		adapter:       NewAdapter(token),
		policy:        policy,
		dedup:         platforms.NewDeduplicator(0, 0),
		dispatcher:    deps.Dispatcher,
		uploads:       deps.Uploads,
		report:        deps.ReportConnection,
		dispatchSlots: make(chan struct{}, workerMaxConcurrentDispatch),
	}
	w.dispatchInbound = deps.Dispatcher.HandleInbound
	return w, nil
}

func (w *Worker) Platform() string { return constants.TelegramPlatformName }

func (w *Worker) TestConnection(ctx context.Context) error {
	_, err := w.adapter.getMe(ctx)
	return err
}

func (w *Worker) Start(ctx context.Context) error {
	bot, err := w.adapter.getMe(ctx)
	if err != nil {
		return err
	}
	w.bot = bot
	ctx, w.cancel = context.WithCancel(ctx)
	w.done = make(chan struct{})
	go func() {
		defer close(w.done)
		w.run(ctx)
		w.dispatches.Wait()
	}()
	return nil
}

func (w *Worker) Stop(ctx context.Context) error {
	if w.cancel == nil {
		return nil
	}
	w.cancel()
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *Worker) run(ctx context.Context) {
	var updateOffset int64
	backoff := constants.TelegramErrorBackoff
	for ctx.Err() == nil {
		updates, err := w.adapter.GetUpdates(ctx, updateOffset, constants.TelegramPollTimeoutSeconds)
		if ctx.Err() != nil {
			return
		}
		if w.report != nil {
			w.report(err)
		}
		if err != nil {
			logging.Warn("telegram_worker_poll_failed", "err", err)
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			backoff = min(2*backoff, 30*time.Second)
			continue
		}
		backoff = constants.TelegramErrorBackoff
		updateOffset = w.processUpdates(ctx, w.adapter, updates, updateOffset)
	}
}

// processUpdates handles each Telegram update and advances the offset.
func (w *Worker) processUpdates(ctx context.Context, adapter *Adapter, updates []update, updateOffset int64) int64 {
	nextOffset := updateOffset
	for _, item := range updates {
		if ctx.Err() != nil {
			break
		}
		if item.UpdateID >= nextOffset {
			nextOffset = item.UpdateID + 1
		}
		if w.dedup.Seen(strconv.FormatInt(item.UpdateID, 10)) {
			continue
		}
		if item.CallbackQuery != nil {
			w.handleApprovalCallback(ctx, item.CallbackQuery, adapter)
			continue
		}
		msg := item.Message
		if msg == nil || msg.From.IsBot {
			continue
		}
		inbound := w.normalizeMessage(msg)
		if !w.policy.Allows(inbound) {
			if !w.policy.AllowsSender(inbound.SenderID) {
				logging.Info("telegram_worker_access_denied", "chat_id", inbound.ChatID, "sender_id", inbound.SenderID)
			}
			continue
		}
		candidates := collectMediaCandidates(msg)
		if len(candidates) > 0 {
			attachmentIDs, attachments, warnErr := w.buildInboundAttachments(ctx, adapter, candidates)
			inbound.AttachmentIDs = attachmentIDs
			inbound.Attachments = attachments
			if warnErr != nil {
				logging.Warn("telegram_worker_media_partial_failed", "chat_id", inbound.ChatID)
				if err := adapter.SendTextWithContext(ctx, inbound.ChatID, "Some attachments failed to process and were skipped.", inbound.Metadata); err != nil {
					logging.Warn("telegram_send_text_failed", "chat_id", inbound.ChatID, "err", err)
				}
			}
		}
		if inbound.Text == "" && len(inbound.AttachmentIDs) == 0 {
			continue
		}
		w.dispatchInboundAsync(ctx, inbound, adapter)
	}
	return nextOffset
}

func (w *Worker) normalizeMessage(msg *message) platforms.InboundMessage {
	text, entities := msg.Text, msg.Entities
	if strings.TrimSpace(text) == "" {
		text, entities = msg.Caption, msg.CaptionEntities
	}
	mentioned := w.bot.ID != 0 && msg.ReplyToMessage != nil && msg.ReplyToMessage.From.ID == w.bot.ID
	var utf16Text []uint16
	for _, entity := range entities {
		switch entity.Type {
		case "mention":
			if w.bot.Username == "" {
				continue
			}
			if utf16Text == nil {
				utf16Text = utf16.Encode([]rune(text))
			}
			if entity.Offset >= 0 && entity.Offset <= len(utf16Text) && entity.Length > 0 && entity.Length <= len(utf16Text)-entity.Offset {
				value := string(utf16.Decode(utf16Text[entity.Offset : entity.Offset+entity.Length]))
				mentioned = mentioned || strings.EqualFold(value, "@"+w.bot.Username)
			}
		case "text_mention":
			mentioned = mentioned || w.bot.ID != 0 && entity.User != nil && entity.User.ID == w.bot.ID
		}
	}
	text = strings.TrimSpace(text)
	if command, username, ok := strings.Cut(text, "@"); ok && strings.HasPrefix(command, "/") &&
		w.bot.Username != "" && strings.EqualFold(username, w.bot.Username) {
		mentioned = true
		text = command
	}
	inbound := platforms.InboundMessage{
		Platform: w.Platform(), ChatID: strconv.FormatInt(msg.Chat.ID, 10),
		SenderID: strconv.FormatInt(msg.From.ID, 10), MessageID: strconv.FormatInt(msg.MessageID, 10),
		SenderName:  strings.TrimSpace(msg.From.FirstName + " " + msg.From.LastName),
		IsGroup:     msg.Chat.Type == "group" || msg.Chat.Type == "supergroup" || msg.Chat.Type == "channel",
		IsMentioned: mentioned, Text: text,
	}
	if inbound.SenderName == "" {
		inbound.SenderName = msg.From.Username
	}
	if msg.MessageThreadID > 0 {
		inbound.ThreadID = strconv.FormatInt(msg.MessageThreadID, 10)
		inbound.Metadata = map[string]string{"message_thread_id": inbound.ThreadID}
	}
	return inbound
}

// dispatchInboundAsync dispatches inbound text without blocking the poll loop on approvals.
func (w *Worker) dispatchInboundAsync(ctx context.Context, inbound platforms.InboundMessage, sender platforms.OutboundSender) {
	if w == nil || sender == nil {
		return
	}
	chatID := strings.TrimSpace(inbound.ChatID)
	sendText := func(ctx context.Context, text string) error {
		if contextual, ok := sender.(platforms.ContextualSender); ok {
			return contextual.SendTextWithContext(ctx, chatID, text, inbound.Metadata)
		}
		return sender.SendText(chatID, text)
	}
	if _, isApproval := platforms.ApprovalCommand(inbound.Text); isApproval {
		if err := w.dispatchInbound(ctx, inbound, sender); err != nil && ctx.Err() == nil {
			logging.Warn("telegram_worker_approval_reply_failed", "chat_id", chatID)
		}
		return
	}
	select {
	case w.dispatchSlots <- struct{}{}:
	default:
		logging.Warn("telegram_worker_dispatch_throttled", "chat_id", chatID)
		if err := sendText(ctx, "System is busy. Please try again later."); err != nil {
			logging.Warn("telegram_send_text_failed", "chat_id", chatID, "err", err)
		}
		return
	}

	w.dispatches.Add(1)
	go func() {
		defer w.dispatches.Done()
		defer func() { <-w.dispatchSlots }()
		taskCtx, cancel := context.WithTimeout(ctx, workerDispatchTimeout)
		defer cancel()
		if err := w.dispatchInbound(taskCtx, inbound, sender); err != nil && ctx.Err() == nil {
			logging.Warn("telegram_worker_dispatch_failed", "chat_id", chatID)
			if sendErr := sendText(ctx, "Failed to process the message. Please try again later."); sendErr != nil {
				logging.Warn("telegram_send_text_failed", "chat_id", chatID, "err", sendErr)
			}
		}
	}()
}

func (w *Worker) buildInboundAttachments(ctx context.Context, adapter *Adapter, candidates []mediaCandidate) ([]string, []platforms.InboundAttachment, error) {
	if len(candidates) > workerMaxAttachmentsPerMsg {
		candidates = candidates[:workerMaxAttachmentsPerMsg]
	}
	inputs := make([]chatsvc.LocalAttachmentFile, 0, len(candidates))
	inboundMeta := make([]platforms.InboundAttachment, 0, len(candidates))
	var skipped int

	type downloadedCandidate struct {
		idx          int
		candidate    mediaCandidate
		data         []byte
		fallbackName string
		err          error
	}
	downloads := make([]downloadedCandidate, len(candidates))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	for i, candidate := range candidates {
		wg.Add(1)
		go func(i int, candidate mediaCandidate) {
			defer wg.Done()
			select {
			case <-ctx.Done():
				downloads[i] = downloadedCandidate{idx: i, candidate: candidate, err: ctx.Err()}
				return
			case sem <- struct{}{}:
			}
			defer func() { <-sem }()

			data, fallbackName, err := adapter.DownloadFile(ctx, candidate.ProviderFileID, workerMaxMediaBytes)
			downloads[i] = downloadedCandidate{
				idx:          i,
				candidate:    candidate,
				data:         data,
				fallbackName: fallbackName,
				err:          err,
			}
		}(i, candidate)
	}
	wg.Wait()

	for _, downloaded := range downloads {
		if downloaded.err != nil {
			skipped++
			continue
		}
		name := selectAttachmentName(downloaded.candidate.Name, downloaded.fallbackName, downloaded.candidate.Source, downloaded.candidate.MimeType)
		inputs = append(inputs, chatsvc.LocalAttachmentFile{
			Name:     name,
			MimeType: downloaded.candidate.MimeType,
			Data:     downloaded.data,
		})
		inboundMeta = append(inboundMeta, platforms.InboundAttachment{
			Source:         downloaded.candidate.Source,
			ProviderFileID: downloaded.candidate.ProviderFileID,
			Name:           name,
			MimeType:       strings.TrimSpace(downloaded.candidate.MimeType),
			SizeBytes:      int64(len(downloaded.data)),
		})
	}
	if len(inputs) == 0 {
		if skipped > 0 {
			return nil, nil, fmt.Errorf("no attachment can be downloaded")
		}
		return nil, nil, nil
	}

	registered, err := w.uploads.RegisterLocalFiles(constants.MessagePlatformSessionIDFor(constants.TelegramPlatformName), inputs)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(registered))
	for i, item := range registered {
		ids = append(ids, item.ID)
		if i < len(inboundMeta) {
			inboundMeta[i].Category = strings.TrimSpace(item.Category)
			inboundMeta[i].MimeType = strings.TrimSpace(item.MimeType)
			inboundMeta[i].SizeBytes = item.SizeBytes
			if strings.TrimSpace(item.Name) != "" {
				inboundMeta[i].Name = item.Name
			}
		}
	}
	if skipped > 0 {
		return ids, inboundMeta, fmt.Errorf("%d attachments failed to process", skipped)
	}
	return ids, inboundMeta, nil
}

func selectAttachmentName(preferred string, fallback string, source string, mimeType string) string {
	name := strings.TrimSpace(preferred)
	if name == "" {
		name = strings.TrimSpace(fallback)
	}
	if name == "" {
		name = strings.TrimSpace(source)
	}
	if name == "" {
		name = "attachment"
	}
	ext := strings.TrimSpace(filepath.Ext(name))
	if ext != "" {
		return name
	}
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/jpeg":
		return name + ".jpg"
	case "image/png":
		return name + ".png"
	case "audio/mpeg":
		return name + ".mp3"
	case "audio/wav", "audio/x-wav":
		return name + ".wav"
	case "audio/ogg":
		return name + ".ogg"
	case "application/pdf":
		return name + ".pdf"
	default:
		return name
	}
}

// handleApprovalCallback handles approval button taps and answers the callback query.
func (w *Worker) handleApprovalCallback(ctx context.Context, query *callbackQuery, adapter *Adapter) {
	answer := func(text string) {
		if err := adapter.answerCallbackQuery(ctx, query.ID, text); err != nil {
			logging.Warn("telegram_answer_callback_failed", "err", err)
		}
	}
	if query.Message == nil {
		answer("Approval message context is missing.")
		return
	}
	chatID := strconv.FormatInt(query.Message.Chat.ID, 10)
	senderID := strconv.FormatInt(query.From.ID, 10)
	if query.From.IsBot || !w.policy.AllowsSender(senderID) {
		logging.Info("telegram_worker_access_denied", "chat_id", chatID, "sender_id", senderID)
		answer("You are not allowed to respond to this approval.")
		return
	}
	data := strings.TrimSpace(query.Data)
	if data == "" {
		answer("Approval command is empty.")
		return
	}
	approved, err := w.dispatcher.HandleTelegramApprovalCallback(chatID, data)
	if err != nil {
		answer("Approval failed: request is invalid or has expired.")
		return
	}
	if approved {
		answer("Approved. Executing now.")
		return
	}
	answer("Execution has been rejected.")
}
