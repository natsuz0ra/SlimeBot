package email

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"slices"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

func parseMessage(raw []byte, self string) (platforms.InboundMessage, bool) {
	e, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return platforms.InboundMessage{}, false
	}
	from, err := e.Header.AddressList("From")
	if err != nil || len(from) != 1 || strings.EqualFold(from[0].Address, self) ||
		strings.EqualFold(strings.TrimSpace(e.Header.Get("Auto-Submitted")), "auto-replied") {
		return platforms.InboundMessage{}, false
	}
	subject := e.Header.Get("Subject")
	if decoded, err := new(mime.WordDecoder).DecodeHeader(subject); err == nil {
		subject = decoded
	}
	body, err := plainText(e.Header.Get, e.Body, 0)
	if err != nil || strings.TrimSpace(body) == "" {
		return platforms.InboundMessage{}, false
	}
	body = strings.TrimSpace(body)
	id := firstID(e.Header.Get("Message-ID"))
	inReplyTo := firstID(e.Header.Get("In-Reply-To"))
	refs := messageIDs(e.Header.Get("References"))
	if len(refs) == 0 && inReplyTo != "" {
		refs = []string{inReplyTo}
	}
	thread := id
	if len(refs) != 0 {
		thread = refs[0]
	}
	return platforms.InboundMessage{ChatID: from[0].Address, SenderID: from[0].Address, SenderName: from[0].Name,
		MessageID: id, ThreadID: thread, Text: body, Metadata: map[string]string{
			"subject": subject, "messageId": id, "references": strings.Join(refs, " "),
		}}, true
}

func plainText(header func(string) string, body io.Reader, depth int) (string, error) {
	if depth > 12 {
		return "", nil
	}
	disposition, _, _ := mime.ParseMediaType(header("Content-Disposition"))
	if disposition == "attachment" {
		return "", nil
	}
	mediaType, params, _ := mime.ParseMediaType(header("Content-Type"))
	switch strings.ToLower(strings.TrimSpace(header("Content-Transfer-Encoding"))) {
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	}
	switch {
	case strings.HasPrefix(mediaType, "multipart/"):
		if params["boundary"] == "" {
			return "", nil
		}
		reader := multipart.NewReader(body, params["boundary"])
		var texts []string
		for {
			part, err := reader.NextRawPart()
			if err == io.EOF {
				return strings.Join(texts, "\n\n"), nil
			}
			if err != nil {
				return "", err
			}
			text, err := plainText(part.Header.Get, part, depth+1)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(text) != "" {
				if mediaType == "multipart/alternative" {
					return text, nil
				}
				texts = append(texts, text)
			}
		}
	case mediaType == "text/plain" || mediaType == "" && header("Content-Type") == "":
		data, err := io.ReadAll(body)
		if err != nil {
			return "", err
		}
		if strings.EqualFold(params["charset"], "iso-8859-1") {
			decoded := make([]rune, len(data))
			for i, b := range data {
				decoded[i] = rune(b)
			}
			return string(decoded), nil
		}
		return strings.ToValidUTF8(string(data), "\uFFFD"), nil
	default:
		return "", nil
	}
}

func messageIDs(value string) []string {
	var ids []string
	for len(ids) < 25 {
		_, tail, ok := strings.Cut(value, "<")
		if !ok {
			break
		}
		id, rest, ok := strings.Cut(tail, ">")
		if !ok {
			break
		}
		if _, _, at := strings.Cut(id, "@"); at && len(id) <= 250 && !strings.ContainsAny(id, "\r\n\x00\t <>") {
			ids = append(ids, "<"+id+">")
		}
		value = rest
	}
	return ids
}

func firstID(value string) string {
	if ids := messageIDs(value); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

func replyMail(from, to, text string, meta map[string]string) []byte {
	subject := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(meta["subject"]))
	if !strings.HasPrefix(strings.ToLower(subject), "re:") {
		subject = strings.TrimSpace("Re: " + subject)
	}
	subject = mime.QEncoding.Encode("UTF-8", subject)
	_, domain, _ := strings.Cut(from, "@")
	headers := []string{
		"From: " + from, "To: " + to, "Subject: " + subject,
		"Date: " + time.Now().Format(time.RFC1123Z), "Message-ID: <" + platforms.NewRequestID() + "@" + domain + ">",
		"Auto-Submitted: auto-replied", "MIME-Version: 1.0", "Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: quoted-printable",
	}
	refs := messageIDs(meta["references"])
	if id := firstID(meta["messageId"]); id != "" {
		headers = append(headers, "In-Reply-To: "+id)
		if !slices.Contains(refs, id) {
			refs = append(refs, id)
		}
	}
	if len(refs) > 0 {
		headers = append(headers, "References: "+strings.Join(refs, "\r\n "))
	}
	var result bytes.Buffer
	result.WriteString(strings.Join(headers, "\r\n") + "\r\n\r\n")
	writer := quotedprintable.NewWriter(&result)
	_, _ = writer.Write([]byte(text))
	_ = writer.Close()
	return result.Bytes()
}

func (a *adapter) send(ctx context.Context, chat, text string, meta map[string]string) error {
	to, err := mail.ParseAddress(chat)
	if err != nil || to.Address != chat || strings.ContainsAny(chat, "\r\n\x00") {
		return platforms.PublicConnectionError("Invalid email recipient.")
	}
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, true)), func(chunk string) error {
		return a.deliver(ctx, chat, replyMail(a.cfg.Address, chat, chunk, meta))
	})
}
