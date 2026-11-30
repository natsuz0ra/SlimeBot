package platforms

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	sbruntime "slimebot/internal/runtime"
)

func TestPlatformClientsUseLiveDefaultProxy(t *testing.T) {
	client, socket := NewHTTPClient(7*time.Second), NewWebSocketDialer()
	if client.Timeout != 7*time.Second || client.Transport != nil {
		t.Fatalf("HTTP client did not defer to the default transport: %+v", client)
	}
	t.Cleanup(func() { _ = sbruntime.SetProxyURL("") })
	for _, proxy := range []string{"http://127.0.0.1:8888", "socks5://127.0.0.1:1080"} {
		if err := sbruntime.SetProxyURL(proxy); err != nil {
			t.Fatal(err)
		}
		req := &http.Request{URL: &url.URL{Scheme: "wss", Host: "api.example.com"}}
		got, err := socket.Proxy(req)
		if err != nil || got == nil || got.String() != proxy || req.URL.Scheme != "wss" {
			t.Fatalf("WebSocket proxy = %v, %v, want %s", got, err, proxy)
		}
		req.URL.Host = "localhost:9000"
		if got, err := socket.Proxy(req); got != nil || err != nil {
			t.Fatalf("loopback proxy = %v, %v", got, err)
		}
	}
}

func TestWebSocketDialerUsesTLSForHTTPSProxy(t *testing.T) {
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "test.invalid:443" {
			t.Errorf("proxy request = %s %s", r.Method, r.Host)
		}
		w.WriteHeader(http.StatusTeapot)
	}))
	defer proxy.Close()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := original.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(proxyURL)
	transport.TLSClientConfig = proxy.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	http.DefaultTransport = transport
	_, _, err = NewWebSocketDialer().DialContext(t.Context(), "wss://test.invalid/socket", nil)
	if err == nil || !strings.Contains(err.Error(), "teapot") {
		t.Fatalf("HTTPS proxy response = %v", err)
	}
}
