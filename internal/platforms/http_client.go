package platforms

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
)

func NewHTTPClient(timeout time.Duration) *http.Client {
	// A nil Transport uses the process default at request time.
	return &http.Client{Timeout: timeout}
}

// WebSocketDialer keeps proxy handling on the context-aware dialing path.
type WebSocketDialer websocket.Dialer

func NewWebSocketDialer() *WebSocketDialer {
	dialer := WebSocketDialer(*websocket.DefaultDialer)
	dialer.Proxy = func(req *http.Request) (*url.URL, error) {
		// ProxyFromEnvironment expects HTTP schemes, even for WebSocket handshakes.
		transport, ok := http.DefaultTransport.(*http.Transport)
		if ok && transport.Proxy != nil {
			proxyRequest := *req
			proxyURL := *req.URL
			switch proxyURL.Scheme {
			case "ws":
				proxyURL.Scheme = "http"
			case "wss":
				proxyURL.Scheme = "https"
			}
			proxyRequest.URL = &proxyURL
			return transport.Proxy(&proxyRequest)
		}
		return nil, nil
	}
	return &dialer
}

func (d *WebSocketDialer) DialContext(ctx context.Context, rawURL string, headers http.Header) (*websocket.Conn, *http.Response, error) {
	dialer := websocket.Dialer(*d)
	if dialer.Proxy == nil {
		return dialer.DialContext(ctx, rawURL, headers)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header = headers
	proxy, err := dialer.Proxy(req)
	if err != nil {
		return nil, nil, err
	}
	if proxy != nil && proxy.Scheme == "https" {
		// Gorilla supplies the HTTP CONNECT exchange. Establish TLS to the
		// proxy first, then let Gorilla negotiate TLS to a wss destination.
		tlsConfig := &tls.Config{}
		if transport, ok := http.DefaultTransport.(*http.Transport); ok && transport.TLSClientConfig != nil {
			tlsConfig = transport.TLSClientConfig.Clone()
		}
		tlsConfig.ServerName = proxy.Hostname()
		tlsConfig.NextProtos = []string{"http/1.1"}
		proxyTLS := &tls.Dialer{Config: tlsConfig}
		dialer.NetDialContext = proxyTLS.DialContext
		dialer.NetDialTLSContext = nil
		connect := *proxy
		connect.Scheme = "http"
		if connect.Port() == "" {
			connect.Host = net.JoinHostPort(connect.Hostname(), "443")
		}
		proxy = &connect
	}
	dialer.Proxy = func(*http.Request) (*url.URL, error) { return proxy, nil }
	return dialer.DialContext(ctx, rawURL, headers)
}
