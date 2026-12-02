package weixin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

var (
	ErrInvalidQRInput = errors.New("A QR code and a valid WeChat iLink HTTPS origin are required.")
	errQRUpstream     = errors.New("WeChat iLink did not return a valid QR response.")
)

type QRStartResult struct {
	QRCode  string `json:"qrcode"`
	QRURL   string `json:"qrUrl"`
	BaseURL string `json:"baseUrl"`
}

type QRPollResult struct {
	Status    string `json:"status"`
	AccountID string `json:"accountId,omitempty"`
	Token     string `json:"token,omitempty"`
	BaseURL   string `json:"baseUrl"`
}

type QRClient struct {
	http *http.Client
}

func NewQRClient() *QRClient {
	client := platforms.NewHTTPClient(35 * time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &QRClient{http: client}
}

func (c *QRClient) Start(ctx context.Context) (QRStartResult, error) {
	var raw struct {
		QRCode string `json:"qrcode"`
		QRURL  string `json:"qrcode_img_content"`
	}
	err := c.get(ctx, platforms.WeixinDefaultBaseURL+"/ilink/bot/get_bot_qrcode", url.Values{"bot_type": {"3"}}, &raw)
	if err != nil {
		return QRStartResult{}, err
	}
	if raw.QRCode == "" || raw.QRURL == "" {
		return QRStartResult{}, errQRUpstream
	}
	return QRStartResult{QRCode: raw.QRCode, QRURL: raw.QRURL, BaseURL: platforms.WeixinDefaultBaseURL}, nil
}

func (c *QRClient) Poll(ctx context.Context, qrcode, baseURL string) (QRPollResult, error) {
	baseURL, err := iLinkOrigin(baseURL)
	qrcode = strings.TrimSpace(qrcode)
	if err != nil || qrcode == "" {
		return QRPollResult{}, ErrInvalidQRInput
	}
	var raw struct {
		Status       string `json:"status"`
		RedirectHost string `json:"redirect_host"`
		AccountID    string `json:"ilink_bot_id"`
		Token        string `json:"bot_token"`
		BaseURL      string `json:"baseurl"`
	}
	err = c.get(ctx, baseURL+"/ilink/bot/get_qrcode_status", url.Values{"qrcode": {qrcode}}, &raw)
	if err != nil {
		return QRPollResult{}, err
	}
	result := QRPollResult{Status: raw.Status, BaseURL: baseURL}
	switch raw.Status {
	case "wait", "scaned", "expired":
	case "scaned_but_redirect":
		origin, err := iLinkOrigin("https://" + raw.RedirectHost)
		if err != nil {
			return QRPollResult{}, errQRUpstream
		}
		result.Status, result.BaseURL = "scaned", origin
	case "confirmed":
		if raw.AccountID == "" || raw.Token == "" {
			return QRPollResult{}, errQRUpstream
		}
		if raw.BaseURL != "" {
			origin, err := iLinkOrigin(raw.BaseURL)
			if err != nil {
				return QRPollResult{}, errQRUpstream
			}
			result.BaseURL = origin
		}
		result.AccountID, result.Token = raw.AccountID, raw.Token
	default:
		return QRPollResult{}, errQRUpstream
	}
	return result, nil
}

// A regional redirect may select another WeChat host. Never send a QR session
// identifier to an arbitrary origin from a query parameter or redirect.
func iLinkOrigin(baseURL string) (string, error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return platforms.WeixinDefaultBaseURL, nil
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.EscapedPath() != "" && u.EscapedPath() != "/" || u.Port() != "" && u.Port() != "443" {
		return "", ErrInvalidQRInput
	}
	host := strings.ToLower(u.Hostname())
	if !strings.HasSuffix(host, ".weixin.qq.com") {
		return "", ErrInvalidQRInput
	}
	return "https://" + host, nil
}

func (c *QRClient) get(ctx context.Context, endpoint string, query url.Values, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return errQRUpstream
	}
	req.Header.Set("iLink-App-Id", "bot")
	const clientVersion = 2<<16 | 2<<8
	req.Header.Set("iLink-App-ClientVersion", strconv.Itoa(clientVersion))
	resp, err := c.http.Do(req)
	if err != nil {
		return errQRUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(target) != nil {
		return errQRUpstream
	}
	return nil
}
