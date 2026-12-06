package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	acpagent "slimebot/internal/acp/agent"
	"slimebot/internal/constants"
	"slimebot/internal/runtime"
	buildversion "slimebot/internal/version"

	"github.com/gorilla/websocket"
)

const acpWSMessageLimit = 128 << 20

var acpWSUpgrader = websocket.Upgrader{
	ReadBufferSize:  32 << 10,
	WriteBufferSize: 32 << 10,
	CheckOrigin: func(r *http.Request) bool {
		return r.Header.Get("Origin") == ""
	},
}

type wsStreamWriter struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (w *wsStreamWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.conn.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *wsStreamWriter) CloseNormal() {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
		time.Now().Add(2*time.Second),
	)
}

func resolvePreferredACPModel(ctx context.Context, core *Core, requested string) string {
	preferred := strings.TrimSpace(requested)
	if preferred != "" || core == nil {
		return preferred
	}
	preferred, _ = core.Repo.GetSetting(ctx, constants.SettingDefaultModel)
	if preferred != "" {
		if _, err := core.ChatService.ResolveLLMConfig(ctx, preferred); err != nil {
			return ""
		}
	}
	return preferred
}

// ACP bridges one stdio ACP client over a loopback WebSocket onto the shared local host core.
func (h *localHost) ACP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.core == nil {
		http.Error(w, "ACP service is unavailable.", http.StatusServiceUnavailable)
		return
	}
	approval := strings.TrimSpace(r.URL.Query().Get("approvalMode"))
	if approval == "" {
		approval = constants.ApprovalModeStandard
	}
	if !acpagent.ValidApprovalMode(approval) {
		http.Error(w, "Invalid approval mode.", http.StatusBadRequest)
		return
	}
	preferred := resolvePreferredACPModel(r.Context(), h.core, r.URL.Query().Get("model"))

	conn, err := acpWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(acpWSMessageLimit)

	pr, pw := io.Pipe()
	connCtx, cancel := context.WithCancel(r.Context())
	defer cancel()

	go func() {
		defer pw.Close()
		for {
			msgType, payload, err := conn.ReadMessage()
			if err != nil {
				cancel()
				return
			}
			if msgType != websocket.BinaryMessage && msgType != websocket.TextMessage {
				continue
			}
			if len(payload) == 0 {
				// Half-close from client (stdin EOF): stop reading without canceling
				// connCtx so any in-flight JSON-RPC response can flush cleanly.
				return
			}
			if _, err := pw.Write(payload); err != nil {
				return
			}
		}
	}()

	writer := &wsStreamWriter{conn: conn}
	acpagent.Serve(connCtx, pr, writer, acpagent.Options{
		Chat:           h.core.ChatService,
		Sessions:       h.core.SessionService,
		Models:         h.core.LLMConfigService,
		Uploads:        h.core.ChatUpload,
		PreferredModel: preferred,
		ApprovalMode:   approval,
		Version:        buildversion.Info().Version,
	}, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	writer.CloseNormal()
}

func dialACPWebSocket(ctx context.Context, state runtime.LocalHostState, cwd, model, approval string) (*websocket.Conn, error) {
	query := url.Values{}
	if strings.TrimSpace(model) != "" {
		query.Set("model", strings.TrimSpace(model))
	}
	if strings.TrimSpace(approval) != "" {
		query.Set("approvalMode", strings.TrimSpace(approval))
	}
	endpoint := "ws://" + state.Address + "/ws/acp"
	if encoded := query.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	headers := http.Header{}
	headers.Set("X-CLI-Token", state.Token)
	if strings.TrimSpace(cwd) != "" {
		headers.Set("X-CLI-Working-Directory", cwd)
	}
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, resp, err := dialer.DialContext(ctx, endpoint, headers)
	if err != nil {
		if resp != nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusNotFound {
				return nil, fmt.Errorf("running SlimeBot host (%s) does not support shared ACP; restart the daemon or host and retry", state.Address)
			}
			return nil, fmt.Errorf("connect ACP bridge (%s): %w", resp.Status, err)
		}
		return nil, fmt.Errorf("connect ACP bridge: %w", err)
	}
	conn.SetReadLimit(acpWSMessageLimit)
	return conn, nil
}

func relayACPClient(ctx context.Context, conn *websocket.Conn, input io.Reader, output io.Writer) error {
	var writeMu sync.Mutex
	writeBinary := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteMessage(websocket.BinaryMessage, data)
	}
	closeSocket := func() {
		writeMu.Lock()
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(time.Second),
		)
		writeMu.Unlock()
		_ = conn.Close()
	}

	stopCancel := context.AfterFunc(ctx, closeSocket)
	defer stopCancel()
	defer conn.Close()

	inputErrCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := input.Read(buf)
			if n > 0 {
				if writeErr := writeBinary(buf[:n]); writeErr != nil {
					inputErrCh <- nil
					return
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					_ = writeBinary(nil)
					inputErrCh <- nil
					return
				}
				inputErrCh <- err
				closeSocket()
				return
			}
		}
	}()

	for {
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			select {
			case readErr := <-inputErrCh:
				if readErr != nil {
					return readErr
				}
			default:
			}
			if ctx.Err() != nil || websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return nil
			}
			return err
		}
		if (msgType != websocket.BinaryMessage && msgType != websocket.TextMessage) || len(payload) == 0 {
			continue
		}
		if _, err := output.Write(payload); err != nil {
			closeSocket()
			return err
		}
	}
}
