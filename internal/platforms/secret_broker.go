package platforms

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"

	"slimebot/internal/constants"
	chatsvc "slimebot/internal/services/chat"
	"slimebot/internal/tools"

	"github.com/google/uuid"
)

const secretDeclinePrefix = commandChoicePrefix + "secret:"

type secretScope struct{ platform, chat, thread string }

func secretScopeFor(message InboundMessage) secretScope {
	if spec, ok := findPlatformSpec(message.Platform); ok {
		message.Platform = spec.ID
	}
	platform, chat := message.approvalScope()
	return secretScope{platform, chat, strings.TrimSpace(message.ThreadID)}
}

type platformSecretRequest struct {
	id        string
	decline   string
	sender    string
	spec      tools.SecretRequest
	expires   time.Time
	response  chan chatsvc.ApprovalResponse
	done      chan struct{}
	submitted bool
}

type secretBroker struct {
	mu      sync.Mutex
	pending map[secretScope]*platformSecretRequest
	replies *Deduplicator
}

func (b *secretBroker) register(scope secretScope, sender string, req chatsvc.ApprovalRequest) (*platformSecretRequest, error) {
	spec, err := tools.ParseSecretRequest(req.Params)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending[scope] != nil {
		return nil, errors.New("a secret request is already active in this conversation")
	}
	if b.pending == nil {
		b.pending = make(map[secretScope]*platformSecretRequest)
	}
	entry := &platformSecretRequest{
		id: req.ToolCallID, decline: secretDeclinePrefix + uuid.NewString(), sender: sender,
		spec: spec, expires: time.Now().Add(constants.AgentApprovalTimeout),
		response: make(chan chatsvc.ApprovalResponse, 1), done: make(chan struct{}),
	}
	b.pending[scope] = entry
	return entry, nil
}

func (b *secretBroker) declineButton(message InboundMessage, data string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry := b.pending[secretScopeFor(message)]
	if entry == nil || entry.sender != message.SenderID || entry.decline != data ||
		entry.submitted || !time.Now().Before(entry.expires) {
		return false
	}
	entry.submitted = true
	entry.response <- chatsvc.ApprovalResponse{ToolCallID: entry.id}
	return true
}

func (b *secretBroker) remove(scope secretScope, entry *platformSecretRequest) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending[scope] != entry || entry == nil {
		return
	}
	delete(b.pending, scope)
	close(entry.done)
	select {
	case response := <-entry.response:
		response.Secrets.Clear()
	default:
	}
}

func (e *platformSecretRequest) wait(ctx context.Context) (*chatsvc.ApprovalResponse, error) {
	ctx, cancel := context.WithDeadline(ctx, e.expires)
	defer cancel()
	select {
	case response := <-e.response:
		return &response, nil
	case <-e.done:
		return nil, context.Canceled
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *platformSecretRequest) prompt(zh bool) string {
	var prompt strings.Builder
	prompt.WriteString(tr(zh, "需要提供敏感信息：", "Sensitive input requested: ") + e.spec.Label + "\n" + e.spec.Reason + "\n")
	if e.spec.URL != "" {
		prompt.WriteString(e.spec.URL + "\n")
	}
	if len(e.spec.Fields) == 0 {
		prompt.WriteString(tr(zh, "请直接回复内容，或发送 /secret 并在后面附上内容。", "Reply with the value, or send /secret followed by the value."))
	} else {
		prompt.WriteString(tr(zh, "请使用以下字段名，每行回复一个 name=value：", "Reply with one name=value per line using these field names:"))
		for _, field := range e.spec.Fields {
			prompt.WriteString("\n- " + field.Name + " (" + field.Label + ")")
			if !field.IsRequired() {
				prompt.WriteString(tr(zh, "（选填）", " (optional)"))
			}
		}
		prompt.WriteString(tr(zh, "\n也可发送 /secret name=value name=value。", "\nYou can also send /secret name=value name=value."))
	}
	prompt.WriteString(tr(zh, "\n回复 /deny 或 /cancel 可拒绝。内容会存入本地临时文件，不会进入模型对话。消息平台可能保留你的回复，请在提交后删除或撤回。", "\nReply /deny or /cancel to decline. The value is stored locally in a temporary file and kept out of the model's conversation. Your messaging service can retain the reply. Delete or recall it after submitting."))
	return prompt.String()
}

// Defer language lookup until the adapter sends a reply, outside the broker lock.
type secretNotice struct{ zh, en string }

func (b *secretBroker) consume(message InboundMessage) (notice secretNotice, saved <-chan bool, pending *platformSecretRequest, handled bool) {
	if strings.TrimSpace(message.Text) == "" || message.choice != nil {
		return secretNotice{}, nil, nil, false
	}
	raw := strings.TrimLeftFunc(message.Text, unicode.IsSpace)
	commandEnd := strings.IndexFunc(raw, unicode.IsSpace)
	if commandEnd < 0 {
		commandEnd = len(raw)
	}
	explicit := strings.EqualFold(raw[:commandEnd], "/secret")
	b.mu.Lock()
	defer b.mu.Unlock()
	scope := secretScopeFor(message)
	dedupKey := ""
	if message.MessageID != "" {
		dedupKey = scope.platform + "\x00" + scope.chat + "\x00" + scope.thread + "\x00" + message.MessageID
		if b.replies != nil && b.replies.contains(dedupKey) {
			return secretNotice{}, nil, nil, true
		}
	}
	entry := b.pending[scope]
	if dedupKey != "" && (explicit || entry != nil && entry.sender == message.SenderID) {
		if b.replies == nil {
			b.replies = NewDeduplicator(0, 0)
		}
		b.replies.Seen(dedupKey)
	}
	if entry == nil || entry.sender != message.SenderID {
		if explicit {
			return secretNotice{"当前会话没有等待你提供敏感信息的请求。", "There is no pending secret request for you in this conversation."}, nil, nil, true
		}
		return secretNotice{}, nil, nil, false
	}
	if !time.Now().Before(entry.expires) {
		return secretNotice{"敏感信息请求已过期。", "The secret request has expired."}, nil, nil, true
	}
	if entry.submitted {
		return secretNotice{"此敏感信息请求已收到回复。", "A response to this secret request has already been submitted."}, nil, nil, true
	}
	command := strings.TrimSpace(raw)
	if strings.EqualFold(command, "/cancel") || strings.EqualFold(command, "/deny") || strings.EqualFold(command, "/reject") {
		entry.submitted = true
		entry.response <- chatsvc.ApprovalResponse{ToolCallID: entry.id}
		return secretNotice{"已拒绝提供敏感信息。", "Secret request declined."}, nil, nil, true
	}
	value := message.Text
	if explicit {
		value = strings.TrimLeftFunc(raw[commandEnd:], unicode.IsSpace)
	}
	secrets, notice := parsePlatformSecret(entry.spec, value, explicit)
	if notice.en != "" {
		secrets.Clear()
		return notice, nil, nil, true
	}
	entry.submitted = true
	ack := make(chan bool, 1)
	entry.response <- chatsvc.ApprovalResponse{ToolCallID: entry.id, Approved: true, Secrets: secrets, SecretDone: ack}
	return secretNotice{}, ack, entry, true
}

func parsePlatformSecret(spec tools.SecretRequest, value string, explicit bool) (tools.SecretPayload, secretNotice) {
	if len(spec.Fields) == 0 {
		if len(value) == 0 || len(value) > tools.MaxSecretBytes {
			return nil, secretNotice{"请提供非空且未超出大小限制的内容。", "Provide a non-empty value within the size limit."}
		}
		return tools.SecretPayload{tools.SecretValueField: []byte(value)}, secretNotice{}
	}
	if len(value) > 2*tools.MaxSecretFields*tools.MaxSecretBytes {
		return nil, secretNotice{"提交的内容过大。", "The submission is too large."}
	}
	allowed := make(map[string]bool, len(spec.Fields))
	for _, field := range spec.Fields {
		allowed[field.Name] = true
	}
	lines := strings.Split(value, "\n")
	if explicit && len(lines) == 1 {
		lines = strings.Fields(value)
	}
	secrets := make(tools.SecretPayload, len(spec.Fields))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		name = strings.TrimSpace(name)
		if !ok || !allowed[name] || secrets[name] != nil || len(value) > tools.MaxSecretBytes {
			return secrets, secretNotice{"请为每个必填字段提供一组 name=value，字段名不能重复，内容不能超出大小限制。", "Use one name=value per required field. Each field name must appear only once and values must fit the size limit."}
		}
		secrets[name] = []byte(value)
	}
	var missing []string
	for _, field := range spec.Fields {
		if len(secrets[field.Name]) != 0 {
			continue
		}
		if field.IsRequired() {
			missing = append(missing, field.Name)
		}
		delete(secrets, field.Name)
	}
	if len(missing) > 0 {
		fields := strings.Join(missing, ", ")
		return secrets, secretNotice{"缺少必填字段：" + fields + "。请一次发送所有必填字段。", "Missing required fields: " + fields + ". Please send all required fields together."}
	}
	if len(secrets) == 0 {
		return secrets, secretNotice{"请填写至少一项，或发送 /cancel 跳过。", "Provide at least one value or send /cancel to skip."}
	}
	return secrets, secretNotice{}
}

// HandleSecretInbound consumes sensitive replies before queueing a regular turn
// or downloading attachments, including when all regular turn slots are busy.
func (d *Dispatcher) HandleSecretInbound(ctx context.Context, message InboundMessage, sender OutboundSender) (bool, error) {
	reply, handled := d.prepareSecretReply(message, sender)
	if reply == nil {
		return handled, nil
	}
	return true, reply(ctx)
}

// Claim input on the receive path, then let the adapter send the reply away
// from its receive loop. Some socket providers acknowledge sends on that loop.
func (d *Dispatcher) prepareSecretReply(message InboundMessage, sender OutboundSender) (func(context.Context) error, bool) {
	notice, saved, entry, handled := d.secrets.consume(message)
	if notice.en == "" && saved == nil {
		return nil, handled
	}
	chatID, metadata := message.ChatID, message.Metadata
	return func(ctx context.Context) error {
		zh := d.isChinese(ctx)
		return sendSecretReply(ctx, sender, chatID, metadata, tr(zh, notice.zh, notice.en), saved, entry, zh)
	}, true
}

func sendSecretReply(ctx context.Context, sender OutboundSender, chatID string, metadata map[string]string, text string, saved <-chan bool, entry *platformSecretRequest, zh bool) error {
	if saved != nil {
		waitCtx, cancel := context.WithDeadline(ctx, entry.expires)
		defer cancel()
		var ok bool
		select {
		case ok = <-saved:
		case <-entry.done:
			select {
			case ok = <-saved:
			default:
			}
		case <-waitCtx.Done():
		}
		text = tr(zh, "无法保存敏感信息，请删除或撤回上一条消息。", "Could not save the secret. Delete or recall your previous message.")
		if ok {
			text = tr(zh, "敏感信息已安全存入本地临时文件。为保护隐私，建议删除或撤回上一条消息。", "Secret received and stored securely in a local temporary file. You can delete your previous message for extra privacy.")
		}
	}
	var err error
	if contextual, ok := sender.(ContextualSender); ok {
		err = contextual.SendTextWithContext(ctx, chatID, text, metadata)
	} else {
		err = sender.SendText(chatID, text)
	}
	if err != nil {
		// Provider error bodies may contain parts of the inbound message.
		return errors.New("could not send secret request confirmation")
	}
	return nil
}
