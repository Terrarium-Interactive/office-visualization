package hub

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Config configures a Hub instance.
type Config struct {
	AgentSecret      string
	AllowedOrigins   []string
	StudioConfig     json.RawMessage
	PingInterval     time.Duration
	PongTimeout      time.Duration
	WriteTimeout     time.Duration
	ViewerBufferSize int
	Now              func() time.Time
}

type agentEntry struct {
	conn   *websocket.Conn
	cancel context.CancelFunc
	state  AgentState
}

type viewerClient struct {
	ch     chan []byte
	conn   *websocket.Conn
	cancel context.CancelFunc
}

// Hub maintains in-memory agent state and fans out real-time updates to viewers.
type Hub struct {
	agentSecret      string
	allowedOrigins   []string
	allowAllOrigins  bool
	studioConfig     json.RawMessage
	pingInterval     time.Duration
	pongTimeout      time.Duration
	writeTimeout     time.Duration
	viewerBufferSize int
	now              func() time.Time

	mu      sync.RWMutex
	agents  map[string]*agentEntry
	viewers map[*viewerClient]struct{}
	closed  bool
}

// New creates a new Hub with safe defaults for omitted optional settings.
func New(cfg Config) *Hub {
	studio := cfg.StudioConfig
	if len(studio) == 0 {
		studio = json.RawMessage(`{}`)
	}

	pingInterval := cfg.PingInterval
	if pingInterval <= 0 {
		pingInterval = DefaultPingInterval
	}

	pongTimeout := cfg.PongTimeout
	if pongTimeout <= 0 {
		pongTimeout = DefaultPongTimeout
	}

	writeTimeout := cfg.WriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = DefaultWriteTimeout
	}

	bufSize := cfg.ViewerBufferSize
	if bufSize <= 0 {
		bufSize = DefaultViewerBufferSize
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	var normalizedOrigins []string
	allowAll := false
	for _, raw := range cfg.AllowedOrigins {
		o := strings.TrimSpace(raw)
		if o == "" {
			continue
		}
		if o == "*" {
			allowAll = true
			continue
		}
		normalizedOrigins = append(normalizedOrigins, strings.TrimRight(strings.ToLower(o), "/"))
	}

	return &Hub{
		agentSecret:      cfg.AgentSecret,
		allowedOrigins:   normalizedOrigins,
		allowAllOrigins:  allowAll,
		studioConfig:     studio,
		pingInterval:     pingInterval,
		pongTimeout:      pongTimeout,
		writeTimeout:     writeTimeout,
		viewerBufferSize: bufSize,
		now:              nowFn,
		agents:           make(map[string]*agentEntry),
		viewers:          make(map[*viewerClient]struct{}),
	}
}

// RegisterAgent stores an agent state, replacing any existing connection with the same ID,
// and broadcasts an agent_upsert event to all connected viewers.
func (h *Hub) RegisterAgent(payload AgentInitPayload, conn *websocket.Conn, cancel context.CancelFunc) (AgentState, bool) {
	now := h.now().UTC().Format(time.RFC3339)
	state := AgentState{
		ID:          payload.ID,
		Name:        payload.Name,
		Role:        payload.Role,
		Tier:        payload.Tier,
		Model:       payload.Model,
		ProjectID:   payload.ProjectID,
		Status:      "idle",
		Task:        "",
		URL:         "",
		ConnectedAt: now,
		UpdatedAt:   now,
	}

	upsertBytes, err := json.Marshal(AgentUpsertMessage{
		Type:  "agent_upsert",
		Agent: state,
	})
	if err != nil {
		return AgentState{}, false
	}

	var replaced *agentEntry
	var slow []*viewerClient

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return AgentState{}, false
	}
	if existing, ok := h.agents[state.ID]; ok {
		replaced = existing
	}
	h.agents[state.ID] = &agentEntry{
		conn:   conn,
		cancel: cancel,
		state:  state,
	}
	slow = h.broadcastLocked(upsertBytes)
	h.mu.Unlock()

	if replaced != nil {
		go func(old *agentEntry) {
			_ = old.conn.Close(CloseCodeReplaced, "replaced by a newer connection")
			old.cancel()
		}(replaced)
	}
	disconnectSlowViewers(slow)

	return state, true
}

// UpdateAgent applies a partial-patch update to the agent owned by conn and broadcasts agent_upsert.
func (h *Hub) UpdateAgent(agentID string, conn *websocket.Conn, msg UpdateMessage) (AgentState, bool) {
	var updated AgentState
	var slow []*viewerClient

	h.mu.Lock()
	entry, ok := h.agents[agentID]
	if !ok || entry.conn != conn {
		h.mu.Unlock()
		return AgentState{}, false
	}

	if msg.Status.Set {
		entry.state.Status = msg.Status.Value
	}
	if msg.ProjectID.Set {
		entry.state.ProjectID = msg.ProjectID.Value
	}
	if msg.Task.Set {
		entry.state.Task = msg.Task.Value
	}
	if msg.URL.Set {
		entry.state.URL = msg.URL.Value
	}
	entry.state.UpdatedAt = h.now().UTC().Format(time.RFC3339)
	updated = entry.state

	upsertBytes, err := json.Marshal(AgentUpsertMessage{
		Type:  "agent_upsert",
		Agent: updated,
	})
	if err == nil {
		slow = h.broadcastLocked(upsertBytes)
	}
	h.mu.Unlock()

	disconnectSlowViewers(slow)
	return updated, true
}

// UnregisterAgent removes the agent if conn is still the active connection for agentID,
// and broadcasts agent_remove to all connected viewers.
func (h *Hub) UnregisterAgent(agentID string, conn *websocket.Conn) {
	var slow []*viewerClient

	h.mu.Lock()
	entry, ok := h.agents[agentID]
	if !ok || entry.conn != conn {
		h.mu.Unlock()
		return
	}
	delete(h.agents, agentID)

	removeBytes, err := json.Marshal(AgentRemoveMessage{
		Type:    "agent_remove",
		AgentID: agentID,
	})
	if err == nil {
		slow = h.broadcastLocked(removeBytes)
	}
	h.mu.Unlock()

	disconnectSlowViewers(slow)
}

// RegisterViewer adds a viewer and enqueues the initial snapshot atomically under the hub lock.
func (h *Hub) RegisterViewer(conn *websocket.Conn, cancel context.CancelFunc) (*viewerClient, bool) {
	client := &viewerClient{
		ch:     make(chan []byte, h.viewerBufferSize),
		conn:   conn,
		cancel: cancel,
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, false
	}

	agents := make([]AgentState, 0, len(h.agents))
	for _, entry := range h.agents {
		agents = append(agents, entry.state)
	}
	sort.Slice(agents, func(i, j int) bool {
		if agents[i].ProjectID != agents[j].ProjectID {
			return agents[i].ProjectID < agents[j].ProjectID
		}
		if agents[i].Name != agents[j].Name {
			return agents[i].Name < agents[j].Name
		}
		return agents[i].ID < agents[j].ID
	})

	snapshotBytes, err := json.Marshal(SnapshotMessage{
		Type:   "snapshot",
		Studio: h.studioConfig,
		Agents: agents,
	})
	if err != nil {
		h.mu.Unlock()
		return nil, false
	}

	client.ch <- snapshotBytes
	h.viewers[client] = struct{}{}
	h.mu.Unlock()

	return client, true
}

// UnregisterViewer removes a viewer from the active broadcast set.
func (h *Hub) UnregisterViewer(client *viewerClient) {
	h.mu.Lock()
	delete(h.viewers, client)
	h.mu.Unlock()
}

// Close gracefully closes all active agent and viewer connections.
func (h *Hub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true

	agents := make([]*agentEntry, 0, len(h.agents))
	for id, entry := range h.agents {
		agents = append(agents, entry)
		delete(h.agents, id)
	}

	viewers := make([]*viewerClient, 0, len(h.viewers))
	for v := range h.viewers {
		viewers = append(viewers, v)
		delete(h.viewers, v)
	}
	h.mu.Unlock()

	for _, a := range agents {
		_ = a.conn.Close(websocket.StatusGoingAway, "server shutting down")
		a.cancel()
	}
	for _, v := range viewers {
		_ = v.conn.Close(websocket.StatusGoingAway, "server shutting down")
		v.cancel()
	}
}

func (h *Hub) broadcastLocked(payload []byte) []*viewerClient {
	var slow []*viewerClient
	for v := range h.viewers {
		select {
		case v.ch <- payload:
		default:
			delete(h.viewers, v)
			slow = append(slow, v)
		}
	}
	return slow
}

func disconnectSlowViewers(slow []*viewerClient) {
	for _, v := range slow {
		go func(client *viewerClient) {
			_ = client.conn.Close(CloseCodeSlowConsumer, "slow consumer")
			client.cancel()
		}(v)
	}
}
