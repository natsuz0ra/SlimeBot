package weixin

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"slimebot/internal/platforms"
)

type qrTransport func(*http.Request) (*http.Response, error)

func (f qrTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWeixinQRHandshakeAndRegionalRedirect(t *testing.T) {
	client := NewQRClient()
	const regional = "https://region.weixin.qq.com"
	requests := 0
	client.http.Transport = qrTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.Header.Get("iLink-App-Id") != "bot" || r.Header.Get("iLink-App-ClientVersion") != "131584" {
			t.Fatalf("unexpected QR request: %s %v", r.Method, r.Header)
		}
		var payload string
		switch requests {
		case 0:
			if r.URL.Path != "/ilink/bot/get_bot_qrcode" || r.URL.Query().Get("bot_type") != "3" {
				t.Fatalf("start URL = %s", r.URL)
			}
			payload = `{"qrcode":"qr&1","qrcode_img_content":"https://weixin.qq.com/qrcode"}`
		case 1:
			if r.URL.Path != "/ilink/bot/get_qrcode_status" || r.URL.Query().Get("qrcode") != "qr&1" {
				t.Fatalf("poll URL = %s", r.URL)
			}
			payload = `{"status":"scaned_but_redirect","redirect_host":"region.weixin.qq.com"}`
		case 2:
			if r.URL.Host != "region.weixin.qq.com" {
				t.Fatalf("regional poll URL = %s", r.URL)
			}
			payload = `{"status":"confirmed","ilink_bot_id":"bot-id","bot_token":"test-credential"}`
		default:
			t.Fatal("unexpected extra QR request")
		}
		requests++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	start, err := client.Start(t.Context())
	if err != nil || start.QRCode == "" || start.BaseURL != platforms.WeixinDefaultBaseURL || start.QRURL == "" {
		t.Fatalf("start = %+v, %v", start, err)
	}
	redirect, err := client.Poll(t.Context(), start.QRCode, start.BaseURL)
	if err != nil || redirect.Status != "scaned" || redirect.BaseURL != regional || redirect.Token != "" {
		t.Fatalf("redirect = %+v, %v", redirect, err)
	}
	confirmed, err := client.Poll(t.Context(), start.QRCode, redirect.BaseURL)
	if err != nil || confirmed.Status != "confirmed" || confirmed.AccountID != "bot-id" ||
		confirmed.Token != "test-credential" || confirmed.BaseURL != regional {
		t.Fatalf("confirmed = %+v, %v", confirmed, err)
	}
}

func TestWeixinQRInputAndErrorsDoNotLeakQRSession(t *testing.T) {
	client := NewQRClient()
	calls := 0
	client.http.Transport = qrTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("upstream QR credential in URL: " + r.URL.String())
	})
	for _, input := range []string{
		"http://ilinkai.weixin.qq.com",
		"https://127.0.0.1",
		"https://ilinkai.weixin.qq.com.example.com",
		"https://example.com@ilinkai.weixin.qq.com",
		"https://ilinkai.weixin.qq.com/path",
	} {
		if _, err := client.Poll(t.Context(), "private-qr", input); !errors.Is(err, ErrInvalidQRInput) {
			t.Fatalf("poll accepted %q: %v", input, err)
		}
	}
	if calls != 0 {
		t.Fatalf("untrusted URLs made %d network calls", calls)
	}
	if _, err := client.Poll(t.Context(), "private-qr", ""); err == nil || strings.Contains(err.Error(), "private-qr") {
		t.Fatalf("poll exposed the upstream QR session: %v", err)
	}
}
