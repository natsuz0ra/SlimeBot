package platforms

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"

	chatsvc "slimebot/internal/services/chat"
)

const (
	MaxPlatformPayload = 4 << 20
	maxAttachmentBytes = 20 << 20
)

func AdapterHTTPClient(timeout time.Duration) *http.Client {
	client := NewHTTPClient(timeout)
	// Many platform URLs carry credentials in the query or path.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func ReadWebhook(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPlatformPayload))
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
	}
	return body, err == nil
}

func JSONResponse(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func Bearer(token string) http.Header {
	h := make(http.Header)
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

// ParsePlatformURL validates administrator-configured HTTP and WebSocket endpoints.
func ParsePlatformURL(raw string, schemes ...string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err == nil && u.Hostname() != "" && u.User == nil && u.Fragment == "" {
		for _, scheme := range schemes {
			if u.Scheme == scheme {
				return u, nil
			}
		}
	}
	return nil, PublicConnectionError("Invalid message platform URL.")
}

func PlatformSocketURL(base, path string) (string, error) {
	u, err := ParsePlatformURL(base, "http", "https", "ws", "wss")
	if err != nil {
		return "", err
	}
	if u.Scheme == "http" {
		u.Scheme = "ws"
	} else if u.Scheme == "https" {
		u.Scheme = "wss"
	}
	return u.JoinPath(path).String(), nil
}

type PlatformHTTPError int

const ErrPlatformUnreachable = PublicConnectionError("Unable to reach the message platform.")

func (e PlatformHTTPError) Error() string {
	if phrase := http.StatusText(int(e)); phrase != "" {
		return "Message platform API returned " + phrase + "."
	}
	return "Message platform API returned an unexpected HTTP status."
}

// PlatformResponseError keeps bounded provider diagnostics separate from the public error.
type PlatformResponseError struct {
	Status      PlatformHTTPError
	Code        int
	BodySnippet string
}

func (e *PlatformResponseError) Error() string {
	if e.Status == 0 {
		return "Message platform API rejected the request."
	}
	return e.Status.Error()
}

func (e *PlatformResponseError) Unwrap() error {
	if e.Status == 0 {
		return nil
	}
	return e.Status
}

var (
	diagnosticURL        = regexp.MustCompile(`(?i)\b(?:https?|wss?)://[^\s<>"']+`)
	diagnosticCredential = regexp.MustCompile(`(?i)\b(?:bearer|basic|qqbot)\s+[a-z0-9._~+/=-]+|\b(?:[a-z0-9_-]*(?:token|secret|password|api[_-]?key|authorization|cookie)[a-z0-9_-]*)\s*['"]?\s*[:=]\s*(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s,;}]+)|\b[a-z0-9_+/=-]{32,}`)
)

func SanitizePlatformDiagnostic(message string, secrets ...string) string {
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	message = diagnosticURL.ReplaceAllString(message, "[URL]")
	message = diagnosticCredential.ReplaceAllString(message, "[redacted]")
	message = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, message))
	if len(message) > 512 {
		end := 512
		for !utf8.RuneStart(message[end]) {
			end--
		}
		message = message[:end]
	}
	return message
}

func platformResponseError(req *http.Request, resp *http.Response) error {
	rejection := &PlatformResponseError{Status: PlatformHTTPError(resp.StatusCode)}
	const readLimit = 4096
	body, err := io.ReadAll(io.LimitReader(resp.Body, readLimit+1))
	if err != nil || len(body) > readLimit {
		return rejection
	}
	var response struct {
		Code        json.RawMessage
		Message     string
		Description string
		Error       json.RawMessage
	}
	message := string(body)
	if json.Unmarshal(body, &response) == nil {
		var number json.Number
		_ = json.Unmarshal(response.Code, &number)
		code, _ := number.Int64()
		rejection.Code = int(code)
		message = response.Message
		if message == "" {
			message = response.Description
		}
		if message == "" {
			_ = json.Unmarshal(response.Error, &message)
		}
	} else if strings.HasPrefix(strings.TrimSpace(message), "<") || strings.HasPrefix(strings.TrimSpace(message), "{") {
		return rejection
	}
	var secrets []string
	for key, values := range req.Header {
		switch key {
		case "Accept", "Content-Type", "User-Agent":
			continue
		}
		for _, value := range values {
			secrets = append(secrets, value)
			if _, credential, ok := strings.Cut(value, " "); ok {
				secrets = append(secrets, credential)
			}
		}
	}
	for _, values := range req.URL.Query() {
		secrets = append(secrets, values...)
	}
	if user := req.URL.User; user != nil {
		password, _ := user.Password()
		secrets = append(secrets, user.Username(), password)
	}
	for _, segment := range strings.Split(req.URL.Path, "/") {
		if len(segment) >= 8 {
			secrets = append(secrets, segment)
		}
	}
	// Requests that put credentials in a JSON body can have them echoed in an error.
	if req.GetBody != nil && req.Header.Get("Content-Type") == "application/json" {
		if copy, err := req.GetBody(); err == nil {
			var fields map[string]json.RawMessage
			if json.NewDecoder(io.LimitReader(copy, readLimit)).Decode(&fields) == nil {
				for key, value := range fields {
					if diagnosticCredential.MatchString(key + "=value") {
						var secret string
						if json.Unmarshal(value, &secret) == nil {
							secrets = append(secrets, secret)
						}
					}
				}
			}
			_ = copy.Close()
		}
	}
	rejection.BodySnippet = SanitizePlatformDiagnostic(message, secrets...)
	return rejection
}

func PlatformRequest(ctx context.Context, client *http.Client, method, endpoint string, headers http.Header, body io.Reader, limit int64) ([]byte, http.Header, error) {
	resp, err := openPlatformResponse(ctx, client, method, endpoint, headers, body)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, nil, PublicConnectionError("Unable to read the message platform response.")
	}
	return data, resp.Header, nil
}

func openPlatformResponse(ctx context.Context, client *http.Client, method, endpoint string, headers http.Header, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, PublicConnectionError("Invalid message platform URL.")
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrPlatformUnreachable
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := platformResponseError(req, resp)
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// StartHTTPStream opens and reconnects a streaming GET. Only the initial response
// has a timeout, so quiet streams stay open until shutdown or server disconnect.
func (a *AdapterRuntime) StartHTTPStream(ctx context.Context, client *http.Client, endpoint string, headers http.Header, read func(io.Reader)) error {
	return a.StartWorker(ctx, func(ctx context.Context) {
		var backoff PlatformBackoff
		for ctx.Err() == nil {
			stream, cancel := context.WithCancel(ctx)
			timeout := time.AfterFunc(15*time.Second, cancel)
			resp, err := openPlatformResponse(stream, client, http.MethodGet, endpoint, headers, nil)
			timeout.Stop()
			if err == nil {
				started := time.Now()
				a.Connected(nil)
				read(resp.Body)
				_ = resp.Body.Close()
				err = PublicConnectionError("Message platform stream disconnected. Reconnecting.")
				if time.Since(started) >= time.Minute {
					backoff.Reset()
				}
			}
			cancel()
			if ctx.Err() != nil {
				return
			}
			a.Connected(err)
			if !backoff.Wait(ctx) {
				return
			}
		}
	})
}

func PlatformJSON(ctx context.Context, client *http.Client, method, endpoint string, headers http.Header, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return PublicConnectionError("Invalid message platform payload.")
		}
		body = bytes.NewReader(data)
		if headers == nil {
			headers = make(http.Header)
		} else {
			headers = headers.Clone()
		}
		headers.Set("Content-Type", "application/json")
	}
	data, _, err := PlatformRequest(ctx, client, method, endpoint, headers, body, MaxPlatformPayload)
	if err != nil {
		return err
	}
	if output != nil && json.Unmarshal(data, output) != nil {
		return PublicConnectionError("Invalid message platform response.")
	}
	return nil
}

func NewRequestID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

// ExpiringToken serializes refreshes. The refresh function returns the provider's lifetime.
type ExpiringToken struct {
	mu        sync.Mutex
	value     string
	refreshAt time.Time
}

func (t *ExpiringToken) Get(ctx context.Context, fetch func(context.Context) (string, time.Duration, error)) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if time.Now().Before(t.refreshAt) {
		return t.value, nil
	}
	value, ttl, err := fetch(ctx)
	if err != nil {
		return "", err
	}
	if value == "" || ttl <= 0 {
		return "", PublicConnectionError("Message platform did not return a valid access token.")
	}
	t.value = value
	t.refreshAt = time.Now().Add(ttl - min(ttl/10, time.Minute))
	return value, nil
}

func (t *ExpiringToken) Invalidate(value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if value == t.value {
		t.refreshAt = time.Time{}
	}
}

// RetryWithFreshToken invalidates any token that send reports as rejected and retries once.
// On the retry, send decides whether to invalidate the replacement token as well.
func (t *ExpiringToken) RetryWithFreshToken(
	ctx context.Context,
	access func(context.Context) (string, error),
	send func(token string, retrying bool) (rejected bool, err error),
) error {
	for retrying := false; ; retrying = true {
		token, err := access(ctx)
		if err != nil {
			return err
		}
		rejected, err := send(token, retrying)
		if rejected {
			t.Invalidate(token)
		}
		if !rejected || retrying {
			return err
		}
	}
}

// ContextCache retains the latest 2,000 chat contexts with bounded memory.
type ContextCache[T any] struct {
	mu     sync.Mutex
	values map[string]T
	order  []string
}

func (c *ContextCache[T]) Put(key string, value T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.values == nil {
		c.values = make(map[string]T)
	}
	if _, exists := c.values[key]; !exists {
		if len(c.order) == DefaultDedupLimit {
			delete(c.values, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, key)
	}
	c.values[key] = value
}

func (c *ContextCache[T]) Get(key string) T {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.values[key]
}

// Update changes an existing context atomically and returns its previous value.
func (c *ContextCache[T]) Update(key string, update func(T) T) T {
	c.mu.Lock()
	defer c.mu.Unlock()
	old, exists := c.values[key]
	if exists {
		c.values[key] = update(old)
	}
	return old
}

func SleepPlatform(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type PlatformBackoff struct{ failures int }

func (b *PlatformBackoff) Reset() { b.failures = 0 }

func (b *PlatformBackoff) Wait(ctx context.Context) bool {
	delays := [...]time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}
	delay := delays[b.failures]
	b.failures = min(b.failures+1, len(delays)-1)
	return SleepPlatform(ctx, delay)
}

// Socket serializes writes and closes reads promptly when the transport context ends.
type Socket struct {
	*websocket.Conn
	mu          sync.Mutex
	cancelClose func() bool
}

func DialPlatformSocket(ctx context.Context, endpoint string, headers http.Header) (*Socket, error) {
	conn, resp, err := NewWebSocketDialer().DialContext(ctx, endpoint, headers)
	if err != nil {
		if resp != nil {
			_ = resp.Body.Close()
		}
		return nil, PublicConnectionError("Unable to connect to the message platform WebSocket.")
	}
	conn.SetReadLimit(MaxPlatformPayload)
	s := &Socket{Conn: conn}
	s.cancelClose = context.AfterFunc(ctx, func() { _ = conn.Close() })
	return s, nil
}

func (s *Socket) Close() error {
	s.cancelClose()
	return s.Conn.Close()
}

func (s *Socket) Write(ctx context.Context, kind int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(8 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = s.SetWriteDeadline(deadline)
	if err := s.WriteMessage(kind, data); err != nil {
		return PublicConnectionError("Message platform WebSocket write failed.")
	}
	return nil
}

func (s *Socket) JSON(ctx context.Context, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return PublicConnectionError("Invalid message platform WebSocket payload.")
	}
	return s.Write(ctx, websocket.TextMessage, data)
}

// StartSocket establishes the initial session, then reconnects while the adapter remains enabled.
func (a *AdapterRuntime) StartSocket(ctx context.Context, connect func(context.Context) (*Socket, error), read func(context.Context, *Socket)) error {
	socket, err := connect(ctx)
	if err != nil {
		return err
	}
	err = a.StartWorker(ctx, func(ctx context.Context) {
		var backoff PlatformBackoff
		for {
			if socket != nil {
				current := socket
				started := time.Now()
				a.Connected(nil)
				stopClose := context.AfterFunc(ctx, func() { _ = current.Conn.Close() })
				read(ctx, current)
				stopClose()
				_ = current.Close()
				if time.Since(started) >= time.Minute {
					backoff.Reset()
				}
			}
			if ctx.Err() != nil {
				return
			}
			a.Connected(PublicConnectionError("Message platform WebSocket disconnected. Reconnecting."))
			if !backoff.Wait(ctx) {
				return
			}
			socket, _ = connect(ctx)
		}
	})
	if err != nil {
		_ = socket.Close()
	}
	return err
}

// RunSocketHeartbeat writes periodically while a read loop owns the socket.
func RunSocketHeartbeat(ctx context.Context, socket *Socket, interval time.Duration, ping func(context.Context) error) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for SleepPlatform(ctx, interval) {
			if ping(ctx) != nil {
				_ = socket.Close()
				return
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

type partialTextDelivery struct{ error }

func (e partialTextDelivery) Unwrap() error { return e.error }

// SendTextChunks records a partial delivery so proactive sends can avoid
// retrying messages whose first chunks have already arrived.
func SendTextChunks(chunks []string, send func(string) error) error {
	for i, chunk := range chunks {
		if err := send(chunk); err != nil {
			return TextDeliveryResult(i, err)
		}
	}
	return nil
}

// TextDeliveryResult preserves partial delivery when adapters split dynamically.
func TextDeliveryResult(sent int, err error) error {
	if sent > 0 && err != nil {
		return partialTextDelivery{err}
	}
	return err
}

// outboundTextChunks leaves formatting and chunking to the platform adapter
// when supported. Generic senders still receive messages within catalog limits.
func outboundTextChunks(sender any, spec PlatformSpec, text string) []string {
	if _, ok := sender.(interface{ ChunksOutboundText() }); ok {
		return []string{text}
	}
	return splitTextForSend(text, spec.MaxMessageLen, spec.MaxMessageUnit)
}

// SplitPlatformText uses the catalog's limits for direct and dispatcher sends.
func SplitPlatformText(platform, text string) []string {
	spec, _ := findPlatformSpec(platform)
	return splitTextForSend(text, spec.MaxMessageLen, spec.MaxMessageUnit)
}

func HTTPSHost(raw string, domains ...string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, domain := range domains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

type PlatformMedia struct {
	ID, Name, MIME, Source, URL string
	Headers                     http.Header
}

func (a *AdapterRuntime) DownloadMedia(ctx context.Context, client *http.Client, message *InboundMessage, candidates []PlatformMedia) error {
	if a.Deps.Uploads == nil || len(candidates) == 0 {
		return nil
	}
	var files []chatsvc.LocalAttachmentFile
	var metadata []InboundAttachment
	failed := len(candidates) > 5
	for _, media := range candidates[:min(5, len(candidates))] {
		data, headers, err := PlatformRequest(ctx, client, http.MethodGet, media.URL, media.Headers, nil, maxAttachmentBytes)
		if err != nil || len(data) == 0 {
			failed = true
			continue
		}
		name := media.Name
		if name == "" {
			_, params, _ := mime.ParseMediaType(headers.Get("Content-Disposition"))
			name = params["filename"]
			if name == "" {
				name = media.Source + "-" + media.ID
			}
		}
		mimeType := media.MIME
		if mimeType == "" {
			mimeType, _, _ = mime.ParseMediaType(headers.Get("Content-Type"))
		}
		files = append(files, chatsvc.LocalAttachmentFile{Name: name, MimeType: mimeType, Data: data})
		metadata = append(metadata, InboundAttachment{ProviderFileID: media.ID, Source: media.Source, Name: name, MimeType: mimeType, SizeBytes: int64(len(data))})
	}
	if len(files) != 0 {
		registered, err := a.Deps.Uploads.RegisterLocalFiles(message.SessionID, files)
		if err != nil {
			return PublicConnectionError("Unable to register message platform attachments.")
		}
		for i, item := range registered {
			message.AttachmentIDs = append(message.AttachmentIDs, item.ID)
			if i < len(metadata) {
				metadata[i].Category = item.Category
				message.Attachments = append(message.Attachments, metadata[i])
			}
		}
	}
	if failed {
		return PublicConnectionError("Unable to download message platform attachments.")
	}
	return nil
}
