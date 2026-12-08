package ntfy

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

const originTag = "slimebot-origin"

var topicName = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

type config struct {
	ServerURL, Topic, Token, Username, Password, ReplyTopic string
	Markdown                                                bool
}

type adapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg    config
	client *http.Client
}

type event struct {
	ID, Event, Topic, Message string
	Tags                      []string
}

func NewRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &adapter{cfg: config{ServerURL: "https://ntfy.sh", Markdown: true}, client: platforms.AdapterHTTPClient(15 * time.Second)}
	rt, err := platforms.NewAdapterRuntime("ntfy", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.cfg.ServerURL) == "" {
		a.cfg.ServerURL = "https://ntfy.sh"
	}
	a.cfg.ServerURL = strings.TrimRight(a.cfg.ServerURL, "/")
	a.AdapterRuntime = rt
	a.AdapterSender = platforms.AdapterSender{Send: a.send}
	return a, nil
}

func (a *adapter) endpoint(topic string) string {
	return a.cfg.ServerURL + "/" + url.PathEscape(topic)
}

func (a *adapter) headers() http.Header {
	h := platforms.Bearer(a.cfg.Token)
	if a.cfg.Token == "" && a.cfg.Username != "" {
		h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(a.cfg.Username+":"+a.cfg.Password)))
	}
	return h
}

func (a *adapter) TestConnection(ctx context.Context) error {
	return platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.endpoint(a.cfg.Topic)+"/json?poll=1&since=1s", a.headers(), nil, nil)
}

func (a *adapter) Start(ctx context.Context) error {
	return a.StartHTTPStream(ctx, platforms.AdapterHTTPClient(0), a.endpoint(a.cfg.Topic)+"/json?since=now", a.headers(), a.read)
}

func (a *adapter) read(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), platforms.MaxPlatformPayload)
	for scanner.Scan() {
		var e event
		if json.Unmarshal(scanner.Bytes(), &e) != nil || e.Event != "message" ||
			e.Topic != a.cfg.Topic || slices.Contains(e.Tags, originTag) || strings.TrimSpace(e.Message) == "" {
			continue
		}
		// ntfy does not include an authenticated publisher identity in message events.
		a.Dispatch(platforms.InboundMessage{ChatID: e.Topic, SenderID: e.Topic, MessageID: e.ID, Text: e.Message}, a, nil)
	}
}

func (a *adapter) send(ctx context.Context, chat string, text string, meta map[string]string) error {
	topic := a.cfg.ReplyTopic
	if topic == "" {
		topic = a.cfg.Topic
	}
	if meta[platforms.ProactiveMetadataKey] == "true" {
		if !topicName.MatchString(chat) {
			return platforms.PublicConnectionError("Invalid ntfy topic.")
		}
		topic = chat
	}
	h := a.headers()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Tags", originTag)
	h.Set("X-SlimeBot-Origin", "1")
	var chunks []string
	if a.cfg.Markdown {
		h.Set("X-Markdown", "yes")
		chunks = platforms.SplitMarkdownText(a.Platform(), text)
	} else {
		chunks = platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, true))
	}
	return platforms.SendTextChunks(chunks, func(chunk string) error {
		_, _, err := platforms.PlatformRequest(ctx, a.client, http.MethodPost, a.endpoint(topic), h, strings.NewReader(chunk), platforms.MaxPlatformPayload)
		return err
	})
}
