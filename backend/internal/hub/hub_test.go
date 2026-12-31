package hub_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/Terrarium-Interactive/office-visualization/backend/internal/hub"
)

const testSecret = "super-secret-agent-token"

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock(t time.Time) *testClock {
	return &testClock{now: t.UTC()}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestServer(t *testing.T, cfg hub.Config) (*httptest.Server, *hub.Hub) {
	t.Helper()
	if cfg.AgentSecret == "" {
		cfg.AgentSecret = testSecret
	}
	h := hub.New(cfg)
	srv := httptest.NewServer(h.Routes())
	t.Cleanup(func() {
		h.Close()
		srv.Close()
	})
	return srv, h
}

func wsURL(srv *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + path
}

func dialAgent(t *testing.T, srv *httptest.Server, secret string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	headers := http.Header{}
	if secret != "" {
		headers.Set("Authorization", "Bearer "+secret)
	}
	return websocket.Dial(ctx, wsURL(srv, "/ws/agent"), &websocket.DialOptions{
		HTTPHeader: headers,
	})
}

func dialViewer(t *testing.T, srv *httptest.Server, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	headers := http.Header{}
	if origin != "" {
		headers.Set("Origin", origin)
	}
	return websocket.Dial(ctx, wsURL(srv, "/ws/view"), &websocket.DialOptions{
		HTTPHeader: headers,
	})
}

func writeText(t *testing.T, conn *websocket.Conn, payload string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, []byte(payload)); err != nil {
		t.Fatalf("writeText failed: %v", err)
	}
}

func readJSON[T any](t *testing.T, conn *websocket.Conn) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("readJSON failed: %v", err)
	}
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("json.Unmarshal(%q) failed: %v", string(data), err)
	}
	return out
}

func expectCloseCode(t *testing.T, conn *websocket.Conn, want websocket.StatusCode) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, _, err := conn.Read(ctx)
	if err == nil {
		t.Fatalf("expected close with code %d, got message without error", want)
	}
	got := websocket.CloseStatus(err)
	if got != want {
		t.Fatalf("expected close code %d, got %d (err: %v)", want, got, err)
	}
}

func TestHealthz(t *testing.T) {
	srv, _ := newTestServer(t, hub.Config{})

	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
}

func TestAgentAuthRejected(t *testing.T) {
	srv, _ := newTestServer(t, hub.Config{AgentSecret: testSecret})

	t.Run("missing header", func(t *testing.T) {
		conn, resp, err := dialAgent(t, srv, "")
		if err == nil {
			conn.CloseNow()
			t.Fatalf("expected auth failure")
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %v", resp)
		}
	})

	t.Run("wrong secret", func(t *testing.T) {
		conn, resp, err := dialAgent(t, srv, "wrong-secret")
		if err == nil {
			conn.CloseNow()
			t.Fatalf("expected auth failure")
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %v", resp)
		}
	})

	t.Run("wrong scheme", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		headers := http.Header{"Authorization": []string{"Basic " + testSecret}}
		conn, resp, err := websocket.Dial(ctx, wsURL(srv, "/ws/agent"), &websocket.DialOptions{
			HTTPHeader: headers,
		})
		if err == nil {
			conn.CloseNow()
			t.Fatalf("expected auth failure")
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %v", resp)
		}
	})
}

func TestAgentProtocolValidation(t *testing.T) {
	srv, _ := newTestServer(t, hub.Config{AgentSecret: testSecret})

	t.Run("first message not init closes with 4001", func(t *testing.T) {
		conn, _, err := dialAgent(t, srv, testSecret)
		if err != nil {
			t.Fatalf("dialAgent failed: %v", err)
		}
		defer conn.CloseNow()

		writeText(t, conn, `{"type":"update","status":"working"}`)
		expectCloseCode(t, conn, hub.CloseCodeInitRequired)
	})

	t.Run("malformed json closes with 4002", func(t *testing.T) {
		conn, _, err := dialAgent(t, srv, testSecret)
		if err != nil {
			t.Fatalf("dialAgent failed: %v", err)
		}
		defer conn.CloseNow()

		writeText(t, conn, `{not-json`)
		expectCloseCode(t, conn, hub.CloseCodeInvalidPayload)
	})

	t.Run("init without agent id closes with 4002", func(t *testing.T) {
		conn, _, err := dialAgent(t, srv, testSecret)
		if err != nil {
			t.Fatalf("dialAgent failed: %v", err)
		}
		defer conn.CloseNow()

		writeText(t, conn, `{"type":"init","agent":{"id":"  ","name":"Alex"}}`)
		expectCloseCode(t, conn, hub.CloseCodeInvalidPayload)
	})

	t.Run("invalid status on update closes with 4002", func(t *testing.T) {
		conn, _, err := dialAgent(t, srv, testSecret)
		if err != nil {
			t.Fatalf("dialAgent failed: %v", err)
		}
		defer conn.CloseNow()

		writeText(t, conn, `{"type":"init","agent":{"id":"dev-1","name":"Alex"}}`)
		writeText(t, conn, `{"type":"update","status":"flying"}`)
		expectCloseCode(t, conn, hub.CloseCodeInvalidPayload)
	})

	t.Run("second init message closes with 4002", func(t *testing.T) {
		conn, _, err := dialAgent(t, srv, testSecret)
		if err != nil {
			t.Fatalf("dialAgent failed: %v", err)
		}
		defer conn.CloseNow()

		writeText(t, conn, `{"type":"init","agent":{"id":"dev-1","name":"Alex"}}`)
		writeText(t, conn, `{"type":"init","agent":{"id":"dev-1","name":"Alex"}}`)
		expectCloseCode(t, conn, hub.CloseCodeInvalidPayload)
	})
}

func TestInitSnapshotUpdateRemoveLifecycle(t *testing.T) {
	t0 := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)
	clock := newTestClock(t0)

	srv, _ := newTestServer(t, hub.Config{
		AgentSecret:    testSecret,
		AllowedOrigins: []string{"*"},
		StudioConfig:   json.RawMessage(`{"name":"Terrarium Studio","links":[{"label":"GitHub","url":"https://github.com/Terrarium-Interactive"}]}`),
		Now:            clock.Now,
	})

	// 1. Connect agent and send init.
	agentConn, _, err := dialAgent(t, srv, testSecret)
	if err != nil {
		t.Fatalf("dialAgent failed: %v", err)
	}
	defer agentConn.CloseNow()

	writeText(t, agentConn, `{
		"type": "init",
		"agent": {
			"id": "dev-1",
			"name": "Alex",
			"role": "developer",
			"tier": "senior",
			"model": "claude-sonnet",
			"project_id": "game-alpha"
		}
	}`)

	// 2. Connect viewer and verify initial snapshot contains studio config and agent in idle status.
	viewerConn, _, err := dialViewer(t, srv, "http://localhost:5173")
	if err != nil {
		t.Fatalf("dialViewer failed: %v", err)
	}
	defer viewerConn.CloseNow()

	// Wait briefly if init hasn't been processed before snapshot.
	snap := readJSON[hub.SnapshotMessage](t, viewerConn)
	if snap.Type != "snapshot" {
		t.Fatalf("expected snapshot, got %q", snap.Type)
	}
	if !strings.Contains(string(snap.Studio), "Terrarium Studio") {
		t.Fatalf("expected studio config in snapshot, got %s", string(snap.Studio))
	}

	var agent hub.AgentState
	if len(snap.Agents) == 1 {
		agent = snap.Agents[0]
	} else {
		upsert := readJSON[hub.AgentUpsertMessage](t, viewerConn)
		if upsert.Type != "agent_upsert" {
			t.Fatalf("expected agent_upsert, got %q", upsert.Type)
		}
		agent = upsert.Agent
	}

	if agent.ID != "dev-1" || agent.Name != "Alex" || agent.Status != "idle" || agent.ProjectID != "game-alpha" {
		t.Fatalf("unexpected initial agent state: %+v", agent)
	}
	if agent.ConnectedAt != "2026-12-31T18:00:00Z" || agent.UpdatedAt != "2026-12-31T18:00:00Z" {
		t.Fatalf("unexpected timestamps: connected=%s updated=%s", agent.ConnectedAt, agent.UpdatedAt)
	}

	// 3. Partial patch update (omitting project_id keeps "game-alpha").
	clock.Advance(5 * time.Minute)
	writeText(t, agentConn, `{
		"type": "update",
		"status": "working",
		"task": "Issue #42: Combat loop",
		"url": "https://github.com/org/game-alpha/issues/42"
	}`)

	upsert1 := readJSON[hub.AgentUpsertMessage](t, viewerConn)
	if upsert1.Type != "agent_upsert" {
		t.Fatalf("expected agent_upsert, got %q", upsert1.Type)
	}
	if upsert1.Agent.Status != "working" ||
		upsert1.Agent.ProjectID != "game-alpha" ||
		upsert1.Agent.Task != "Issue #42: Combat loop" ||
		upsert1.Agent.URL != "https://github.com/org/game-alpha/issues/42" {
		t.Fatalf("unexpected updated agent state: %+v", upsert1.Agent)
	}
	if upsert1.Agent.ConnectedAt != "2026-12-31T18:00:00Z" || upsert1.Agent.UpdatedAt != "2026-12-31T18:05:00Z" {
		t.Fatalf("unexpected timestamps after update: %+v", upsert1.Agent)
	}

	// 4. Partial patch clearing task via null and url via "".
	clock.Advance(1 * time.Minute)
	writeText(t, agentConn, `{"type":"update","status":"idle","task":null,"url":""}`)

	upsert2 := readJSON[hub.AgentUpsertMessage](t, viewerConn)
	if upsert2.Agent.Status != "idle" || upsert2.Agent.Task != "" || upsert2.Agent.URL != "" || upsert2.Agent.ProjectID != "game-alpha" {
		t.Fatalf("unexpected cleared agent state: %+v", upsert2.Agent)
	}

	// 5. Disconnect agent -> viewer receives agent_remove.
	_ = agentConn.Close(websocket.StatusNormalClosure, "bye")

	removeMsg := readJSON[hub.AgentRemoveMessage](t, viewerConn)
	if removeMsg.Type != "agent_remove" || removeMsg.AgentID != "dev-1" {
		t.Fatalf("expected agent_remove for dev-1, got %+v", removeMsg)
	}

	// 6. A new viewer sees an empty agents slice.
	viewer2, _, err := dialViewer(t, srv, "http://localhost:5173")
	if err != nil {
		t.Fatalf("dialViewer 2 failed: %v", err)
	}
	defer viewer2.CloseNow()

	snap2 := readJSON[hub.SnapshotMessage](t, viewer2)
	if len(snap2.Agents) != 0 {
		t.Fatalf("expected 0 agents after disconnect, got %d", len(snap2.Agents))
	}
}

func TestDuplicateAgentIDReplacement(t *testing.T) {
	srv, _ := newTestServer(t, hub.Config{
		AgentSecret:    testSecret,
		AllowedOrigins: []string{"*"},
	})

	viewer, _, err := dialViewer(t, srv, "http://localhost:5173")
	if err != nil {
		t.Fatalf("dialViewer failed: %v", err)
	}
	defer viewer.CloseNow()
	_ = readJSON[hub.SnapshotMessage](t, viewer)

	// Connect first agent with id dev-1.
	agent1, _, err := dialAgent(t, srv, testSecret)
	if err != nil {
		t.Fatalf("dialAgent 1 failed: %v", err)
	}
	defer agent1.CloseNow()

	writeText(t, agent1, `{"type":"init","agent":{"id":"dev-1","name":"Alex v1","role":"developer"}}`)
	upsert1 := readJSON[hub.AgentUpsertMessage](t, viewer)
	if upsert1.Agent.Name != "Alex v1" {
		t.Fatalf("expected Alex v1, got %q", upsert1.Agent.Name)
	}

	// Connect second agent with same id dev-1.
	agent2, _, err := dialAgent(t, srv, testSecret)
	if err != nil {
		t.Fatalf("dialAgent 2 failed: %v", err)
	}
	defer agent2.CloseNow()

	writeText(t, agent2, `{"type":"init","agent":{"id":"dev-1","name":"Alex v2","role":"developer"}}`)

	// First agent must be closed with CloseCodeReplaced (4003).
	expectCloseCode(t, agent1, hub.CloseCodeReplaced)

	// Viewer must receive agent_upsert for Alex v2, and NOT an agent_remove from agent1's cleanup.
	upsert2 := readJSON[hub.AgentUpsertMessage](t, viewer)
	if upsert2.Type != "agent_upsert" || upsert2.Agent.Name != "Alex v2" {
		t.Fatalf("expected agent_upsert for Alex v2, got %+v", upsert2)
	}

	// Verify no stray agent_remove arrives and a new snapshot still contains Alex v2.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, stray, err := viewer.Read(ctx)
	if err == nil {
		t.Fatalf("unexpected message after replacement: %s", string(stray))
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected timeout waiting for stray message, got: %v", err)
	}

	viewer2, _, err := dialViewer(t, srv, "http://localhost:5173")
	if err != nil {
		t.Fatalf("dialViewer 2 failed: %v", err)
	}
	defer viewer2.CloseNow()
	snap := readJSON[hub.SnapshotMessage](t, viewer2)
	if len(snap.Agents) != 1 || snap.Agents[0].Name != "Alex v2" {
		t.Fatalf("expected Alex v2 in snapshot, got %+v", snap.Agents)
	}
}

func TestViewOriginFiltering(t *testing.T) {
	srv, _ := newTestServer(t, hub.Config{
		AgentSecret:    testSecret,
		AllowedOrigins: []string{"https://studio.example.com"},
	})

	t.Run("disallowed origin rejected", func(t *testing.T) {
		conn, resp, err := dialViewer(t, srv, "https://evil.example.com")
		if err == nil {
			conn.CloseNow()
			t.Fatalf("expected 403 for disallowed origin")
		}
		if resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403, got %v", resp)
		}
	})

	t.Run("missing origin rejected when allowlist configured", func(t *testing.T) {
		conn, resp, err := dialViewer(t, srv, "")
		if err == nil {
			conn.CloseNow()
			t.Fatalf("expected 403 for missing origin")
		}
		if resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403, got %v", resp)
		}
	})

	t.Run("allowed origin accepted", func(t *testing.T) {
		conn, _, err := dialViewer(t, srv, "https://studio.example.com")
		if err != nil {
			t.Fatalf("expected allowed origin to succeed: %v", err)
		}
		defer conn.CloseNow()

		snap := readJSON[hub.SnapshotMessage](t, conn)
		if snap.Type != "snapshot" {
			t.Fatalf("expected snapshot, got %q", snap.Type)
		}
	})
}

func TestViewerReadOnlyClosesOnData(t *testing.T) {
	srv, _ := newTestServer(t, hub.Config{
		AgentSecret:    testSecret,
		AllowedOrigins: []string{"*"},
	})

	viewer, _, err := dialViewer(t, srv, "http://localhost:5173")
	if err != nil {
		t.Fatalf("dialViewer failed: %v", err)
	}
	defer viewer.CloseNow()
	_ = readJSON[hub.SnapshotMessage](t, viewer)

	writeText(t, viewer, `{"type":"command","action":"reboot"}`)
	expectCloseCode(t, viewer, websocket.StatusPolicyViolation)
}

func TestSlowViewerDisconnectedWithoutBlockingOthers(t *testing.T) {
	srv, _ := newTestServer(t, hub.Config{
		AgentSecret:      testSecret,
		AllowedOrigins:   []string{"*"},
		ViewerBufferSize: 2,
	})

	// Slow viewer connects and never reads.
	slowViewer, _, err := dialViewer(t, srv, "http://localhost:5173")
	if err != nil {
		t.Fatalf("dialViewer slow failed: %v", err)
	}
	defer slowViewer.CloseNow()

	// Fast viewer connects and reads snapshot.
	fastViewer, _, err := dialViewer(t, srv, "http://localhost:5173")
	if err != nil {
		t.Fatalf("dialViewer fast failed: %v", err)
	}
	defer fastViewer.CloseNow()
	_ = readJSON[hub.SnapshotMessage](t, fastViewer)

	agent, _, err := dialAgent(t, srv, testSecret)
	if err != nil {
		t.Fatalf("dialAgent failed: %v", err)
	}
	defer agent.CloseNow()

	writeText(t, agent, `{"type":"init","agent":{"id":"dev-1","name":"Alex"}}`)
	_ = readJSON[hub.AgentUpsertMessage](t, fastViewer)

	const updates = 10
	for i := 0; i < updates; i++ {
		writeText(t, agent, `{"type":"update","status":"working","task":"burst"}`)
	}

	for i := 0; i < updates; i++ {
		msg := readJSON[hub.AgentUpsertMessage](t, fastViewer)
		if msg.Type != "agent_upsert" || msg.Agent.Task != "burst" {
			t.Fatalf("fast viewer got unexpected message: %+v", msg)
		}
	}
}
