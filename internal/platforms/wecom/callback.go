package wecom

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"slimebot/internal/platforms"
)

type appConfig struct{ CorpID, CorpSecret, AgentID, Token, EncodingAESKey string }

type callbackAdapter struct {
	*platforms.AdapterRuntime
	platforms.AdapterSender
	cfg     appConfig
	crypto  *WXBizMsgCrypt
	agentID int64
	client  *http.Client
	api     string
	token   platforms.ExpiringToken
}

func NewCallbackRuntimeAdapter(raw string, deps platforms.AdapterDeps) (platforms.RuntimeAdapter, error) {
	a := &callbackAdapter{client: platforms.AdapterHTTPClient(15 * time.Second), api: "https://qyapi.weixin.qq.com/cgi-bin"}
	rt, err := platforms.NewAdapterRuntime("wecom_callback", raw, &a.cfg, deps)
	if err != nil {
		return nil, err
	}
	a.crypto, err = NewWXBizMsgCrypt(a.cfg.Token, a.cfg.EncodingAESKey, a.cfg.CorpID)
	if err != nil {
		return nil, err
	}
	a.agentID, err = strconv.ParseInt(a.cfg.AgentID, 10, 64)
	if err != nil || a.agentID <= 0 {
		return nil, platforms.PublicConnectionError("Invalid WeCom agent ID.")
	}
	a.AdapterRuntime = rt
	a.AdapterSender.Send = a.send
	return a, nil
}

func (a *callbackAdapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if !platforms.WebhookMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	q := r.URL.Query()
	encrypted := q.Get("echostr")
	if r.Method == http.MethodPost {
		body, ok := platforms.ReadWebhook(w, r)
		if !ok {
			return
		}
		var payload struct{ Encrypt string }
		if xml.Unmarshal(body, &payload) != nil || payload.Encrypt == "" {
			http.Error(w, "Invalid WeCom callback", http.StatusBadRequest)
			return
		}
		encrypted = payload.Encrypt
	}
	plain, err := a.crypto.Decrypt(q.Get("msg_signature"), q.Get("timestamp"), q.Get("nonce"), encrypted)
	if err != nil {
		http.Error(w, "Invalid WeCom credentials", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.Method == http.MethodGet {
		_, _ = w.Write(plain)
		return
	}
	var m struct {
		MsgType, MsgId, Content, FromUserName, ToUserName string
		AgentID                                           int64 `xml:"AgentID"`
	}
	if xml.Unmarshal(plain, &m) != nil {
		http.Error(w, "Invalid WeCom message", http.StatusBadRequest)
		return
	}
	if m.MsgType == "text" && m.ToUserName == a.cfg.CorpID && (m.AgentID == 0 || m.AgentID == a.agentID) {
		a.Dispatch(platforms.InboundMessage{ChatID: m.FromUserName, SenderID: m.FromUserName, MessageID: m.MsgId, Text: m.Content}, a, nil)
	}
	_, _ = w.Write([]byte("success"))
}

type accessResponse struct {
	ErrCode     int
	AccessToken string `json:"access_token"`
	Expires     int    `json:"expires_in"`
}

func (a *callbackAdapter) access(ctx context.Context) (string, error) {
	return a.token.Get(ctx, func(ctx context.Context) (string, time.Duration, error) {
		var response accessResponse
		query := url.Values{"corpid": {a.cfg.CorpID}, "corpsecret": {a.cfg.CorpSecret}}
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodGet, a.api+"/gettoken?"+query.Encode(), nil, nil, &response); err != nil {
			return "", 0, err
		}
		if response.ErrCode != 0 {
			return "", 0, platforms.PublicConnectionError("WeCom rejected the app credentials.")
		}
		return response.AccessToken, time.Duration(response.Expires) * time.Second, nil
	})
}

func (a *callbackAdapter) TestConnection(ctx context.Context) error {
	_, err := a.access(ctx)
	return err
}

func (a *callbackAdapter) send(ctx context.Context, chat, text string, _ map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitPlatformText(a.Platform(), platforms.StripMarkdown(text, true)), func(chunk string) error {
		payload := map[string]any{"touser": chat, "msgtype": "text", "agentid": a.agentID, "text": map[string]string{"content": chunk}, "safe": 0}
		if err := a.deliver(ctx, payload); err != nil {
			return err
		}
		return nil
	})
}

func (a *callbackAdapter) deliver(ctx context.Context, payload any) error {
	return a.token.RetryWithFreshToken(ctx, a.access, func(token string, _ bool) (bool, error) {
		var response struct {
			ErrCode     int
			InvalidUser string `json:"invaliduser"`
		}
		if err := platforms.PlatformJSON(ctx, a.client, http.MethodPost, a.api+"/message/send?access_token="+url.QueryEscape(token), nil, payload, &response); err != nil {
			return false, err
		}
		switch response.ErrCode {
		case 0:
			if response.InvalidUser == "" {
				return false, nil
			}
			return false, platforms.PublicConnectionError("WeCom rejected the message recipient.")
		case 40014, 42001:
			return true, platforms.PublicConnectionError("WeCom rejected the app access token.")
		default:
			return false, platforms.PublicConnectionError("WeCom rejected the message.")
		}
	})
}
