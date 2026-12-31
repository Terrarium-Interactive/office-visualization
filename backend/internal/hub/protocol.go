package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	MaxAgentMessageBytes = 16 * 1024

	DefaultPingInterval     = 30 * time.Second
	DefaultPongTimeout      = 10 * time.Second
	DefaultWriteTimeout     = 10 * time.Second
	DefaultViewerBufferSize = 64

	CloseCodeInitRequired   websocket.StatusCode = 4001
	CloseCodeInvalidPayload websocket.StatusCode = 4002
	CloseCodeReplaced       websocket.StatusCode = 4003
	CloseCodeSlowConsumer   websocket.StatusCode = 4008
)

var validStatuses = map[string]struct{}{
	"idle":        {},
	"working":     {},
	"testing":     {},
	"handoff":     {},
	"needs_human": {},
	"blocked":     {},
}

// IsValidStatus reports whether s is one of the allowed agent statuses.
func IsValidStatus(s string) bool {
	_, ok := validStatuses[s]
	return ok
}

// AgentState represents the public state of a connected agent.
type AgentState struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Tier        string `json:"tier"`
	Model       string `json:"model"`
	ProjectID   string `json:"project_id"`
	Status      string `json:"status"`
	Task        string `json:"task"`
	URL         string `json:"url"`
	ConnectedAt string `json:"connected_at"`
	UpdatedAt   string `json:"updated_at"`
}

// AgentInitPayload contains the static metadata sent in an init message.
type AgentInitPayload struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Tier      string `json:"tier"`
	Model     string `json:"model"`
	ProjectID string `json:"project_id"`
}

// InitMessage is the required first message from an agent.
type InitMessage struct {
	Type  string           `json:"type"`
	Agent AgentInitPayload `json:"agent"`
}

// OptionalString distinguishes between an omitted JSON field and an explicit value (including null or "").
type OptionalString struct {
	Set   bool
	Value string
}

// UnmarshalJSON marks the field as present; JSON null clears the string to "".
func (o *OptionalString) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Value = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	o.Value = s
	return nil
}

// UpdateMessage carries partial-patch updates from an agent.
type UpdateMessage struct {
	Type      string         `json:"type"`
	Status    OptionalString `json:"status"`
	ProjectID OptionalString `json:"project_id"`
	Task      OptionalString `json:"task"`
	URL       OptionalString `json:"url"`
}

type messageEnvelope struct {
	Type string `json:"type"`
}

// SnapshotMessage is sent immediately to viewers upon connection.
type SnapshotMessage struct {
	Type   string          `json:"type"`
	Studio json.RawMessage `json:"studio"`
	Agents []AgentState    `json:"agents"`
}

// AgentUpsertMessage notifies viewers that an agent joined or updated its state.
type AgentUpsertMessage struct {
	Type  string     `json:"type"`
	Agent AgentState `json:"agent"`
}

// AgentRemoveMessage notifies viewers that an agent disconnected.
type AgentRemoveMessage struct {
	Type    string `json:"type"`
	AgentID string `json:"agent_id"`
}

func parseMessageType(data []byte) (string, error) {
	var env messageEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return "", fmt.Errorf("invalid JSON: %w", err)
	}
	return env.Type, nil
}

func parseInitMessage(data []byte) (InitMessage, error) {
	var msg InitMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		return InitMessage{}, fmt.Errorf("invalid init payload: %w", err)
	}
	if strings.TrimSpace(msg.Agent.ID) == "" {
		return InitMessage{}, errors.New("agent.id is required")
	}
	return msg, nil
}

func parseUpdateMessage(data []byte) (UpdateMessage, error) {
	var msg UpdateMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		return UpdateMessage{}, fmt.Errorf("invalid update payload: %w", err)
	}
	if msg.Status.Set && !IsValidStatus(msg.Status.Value) {
		return UpdateMessage{}, fmt.Errorf("invalid status %q", msg.Status.Value)
	}
	return msg, nil
}
