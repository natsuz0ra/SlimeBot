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

func (e *platformSecretRequest) prompt() string {
	var prompt strings.Builder
	prompt.WriteString("Sensitive input requested: " + e.spec.Label + "\n" + e.spec.Reason + "\n")
	if e.spec.URL != "" {
		prompt.WriteString(e.spec.URL + "\n")
	}
	if len(e.spec.Fields) == 0 {
		prompt.WriteString("Reply with the value, or send /secret followed by the value.")
	} else {
		prompt.WriteString("Reply with one name=value per line using these field names:")
		for _, field := range e.spec.Fields {
			prompt.WriteString("\n- " + field.Name + " (" + field.Label + ")")
		}
		prompt.WriteString("\nYou can also send /secret name=value name=value.")
	}
	prompt.WriteString("\nReply /deny or /cancel to decline. The value is stored locally in a temporary file and kept out of the model's conversation. Your messaging service can retain the reply. Delete or recall it after submitting.")
	return prompt.String()
}

func (b *secretBroker) consume(message InboundMessage) (text string, saved <-chan bool, pending *platformSecretRequest, handled bool) {
	if strings.TrimSpace(message.Text) == "" || message.choice != nil {
		return "", nil, nil, false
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
			return "", nil, nil, true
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
			return "There is no pending secret request for you in this conversation.", nil, nil, true
		}
		return "", nil, nil, false
	}
	if !time.Now().Before(entry.expires) {
		return "The secret request has expired.", nil, nil, true
	}
	if entry.submitted {
		return "A response to this secret request has already been submitted.", nil, nil, true
	}
	command := strings.TrimSpace(raw)
	if strings.EqualFold(command, "/cancel") || strings.EqualFold(command, "/deny") || strings.EqualFold(command, "/reject") {
		entry.submitted = true
		entry.response <- chatsvc.ApprovalResponse{ToolCallID: entry.id}
		return "Secret request declined.", nil, nil, true
	}
	value := message.Text
	if explicit {
		value = strings.TrimLeftFunc(raw[commandEnd:], unicode.IsSpace)
	}
	secrets, notice := parsePlatformSecret(entry.spec, value, explicit)
	if notice != "" {
		secrets.Clear()
		return notice, nil, nil, true
	}
	entry.submitted = true
	ack := make(chan bool, 1)
	entry.response <- chatsvc.ApprovalResponse{ToolCallID: entry.id, Approved: true, Secrets: secrets, SecretDone: ack}
	return "", ack, entry, true
}

func parsePlatformSecret(spec tools.SecretRequest, value string, explicit bool) (tools.SecretPayload, string) {
	if len(spec.Fields) == 0 {
		if len(value) == 0 || len(value) > tools.MaxSecretBytes {
			return nil, "Provide a non-empty value within the size limit."
		}
		return tools.SecretPayload{tools.SecretValueField: []byte(value)}, ""
	}
	if len(value) > 2*tools.MaxSecretFields*tools.MaxSecretBytes {
		return nil, "The submission is too large."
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
			return secrets, "Use one name=value per required field. Each field name must appear only once and values must fit the size limit."
		}
		secrets[name] = []byte(value)
	}
	var missing []string
	for _, field := range spec.Fields {
		if len(secrets[field.Name]) == 0 {
			missing = append(missing, field.Name)
		}
	}
	if len(missing) > 0 {
		return secrets, "Missing required fields: " + strings.Join(missing, ", ") + ". Please send all fields together."
	}
	return secrets, ""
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
	text, saved, entry, handled := d.secrets.consume(message)
	if text == "" && saved == nil {
		return nil, handled
	}
	chatID, metadata := message.ChatID, message.Metadata
	return func(ctx context.Context) error {
		return sendSecretReply(ctx, sender, chatID, metadata, text, saved, entry)
	}, true
}

func sendSecretReply(ctx context.Context, sender OutboundSender, chatID string, metadata map[string]string, text string, saved <-chan bool, entry *platformSecretRequest) error {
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
		text = "Could not save the secret. Delete or recall your previous message."
		if ok {
			text = "Secret received and stored securely in a local temporary file. You can delete your previous message for extra privacy."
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
