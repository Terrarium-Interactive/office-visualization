package hub

import (
	"context"
	"crypto/subtle"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Routes returns an http.Handler wired with /healthz, /ws/agent, and /ws/view.
func (h *Hub) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.handleHealthz)
	mux.HandleFunc("GET /ws/agent", h.handleAgentWS)
	mux.HandleFunc("GET /ws/view", h.handleViewWS)
	return mux
}

func (h *Hub) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (h *Hub) authenticateAgent(r *http.Request) bool {
	if h.agentSecret == "" {
		return false
	}
	authHeader := r.Header.Get("Authorization")
	scheme, token, ok := strings.Cut(authHeader, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(h.agentSecret)) == 1
}

func (h *Hub) isOriginAllowed(r *http.Request) bool {
	if h.allowAllOrigins {
		return true
	}

	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if len(h.allowedOrigins) > 0 {
		if origin == "" {
			return false
		}
		normalized := strings.TrimRight(strings.ToLower(origin), "/")
		for _, allowed := range h.allowedOrigins {
			if normalized == allowed {
				return true
			}
		}
		return false
	}

	// Default when ALLOWED_ORIGINS is unset: allow missing Origin (non-browser clients)
	// or same-host Origin matching the request Host header.
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, r.Host)
}

func (h *Hub) handleAgentWS(w http.ResponseWriter, r *http.Request) {
	if !h.authenticateAgent(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(MaxAgentMessageBytes)

	connCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer conn.CloseNow()

	go h.runHeartbeat(connCtx, conn, cancel)

	// First message must be "init".
	msgType, data, err := conn.Read(connCtx)
	if err != nil {
		return
	}
	if msgType != websocket.MessageText {
		_ = conn.Close(CloseCodeInitRequired, "first message must be init")
		return
	}

	kind, err := parseMessageType(data)
	if err != nil {
		_ = conn.Close(CloseCodeInvalidPayload, err.Error())
		return
	}
	if kind != "init" {
		_ = conn.Close(CloseCodeInitRequired, "first message must be init")
		return
	}

	initMsg, err := parseInitMessage(data)
	if err != nil {
		_ = conn.Close(CloseCodeInvalidPayload, err.Error())
		return
	}

	agentID := initMsg.Agent.ID
	if _, ok := h.RegisterAgent(initMsg.Agent, conn, cancel); !ok {
		_ = conn.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	defer h.UnregisterAgent(agentID, conn)

	// Subsequent messages must be "update".
	for {
		msgType, data, err := conn.Read(connCtx)
		if err != nil {
			return
		}
		if msgType != websocket.MessageText {
			_ = conn.Close(CloseCodeInvalidPayload, "text message expected")
			return
		}

		kind, err := parseMessageType(data)
		if err != nil {
			_ = conn.Close(CloseCodeInvalidPayload, err.Error())
			return
		}
		if kind != "update" {
			_ = conn.Close(CloseCodeInvalidPayload, "expected update message")
			return
		}

		updateMsg, err := parseUpdateMessage(data)
		if err != nil {
			_ = conn.Close(CloseCodeInvalidPayload, err.Error())
			return
		}

		if _, ok := h.UpdateAgent(agentID, conn, updateMsg); !ok {
			return
		}
	}
}

func (h *Hub) handleViewWS(w http.ResponseWriter, r *http.Request) {
	if !h.isOriginAllowed(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}

	conn.SetReadLimit(1024)

	connCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer conn.CloseNow()

	client, ok := h.RegisterViewer(conn, cancel)
	if !ok {
		_ = conn.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	defer h.UnregisterViewer(client)

	// Enforce read-only viewer socket while pumping Ping/Pong/Close control frames.
	go func() {
		defer cancel()
		if _, _, err := conn.Read(connCtx); err == nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "viewer endpoint is read-only")
		}
	}()

	go h.runHeartbeat(connCtx, conn, cancel)

	for {
		select {
		case <-connCtx.Done():
			return
		case payload := <-client.ch:
			writeCtx, writeCancel := context.WithTimeout(connCtx, h.writeTimeout)
			err := conn.Write(writeCtx, websocket.MessageText, payload)
			writeCancel()
			if err != nil {
				return
			}
		}
	}
}

func (h *Hub) runHeartbeat(ctx context.Context, conn *websocket.Conn, cancel context.CancelFunc) {
	ticker := time.NewTicker(h.pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, pingCancel := context.WithTimeout(ctx, h.pongTimeout)
			err := conn.Ping(pingCtx)
			pingCancel()
			if err != nil {
				_ = conn.Close(websocket.StatusGoingAway, "ping timeout")
				cancel()
				return
			}
		}
	}
}
