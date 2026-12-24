package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/service"
)

func readExecutionEvent(t *testing.T, conn *websocket.Conn) service.ExecutionEvent {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var ev service.ExecutionEvent
	if err := conn.ReadJSON(&ev); err != nil {
		t.Fatalf("read execution event: %v", err)
	}
	return ev
}

func TestExecutionQueueDispatchAndAckHTTPFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	execution := service.NewExecutionService(database)
	authn := auth.NewCookie(database, []byte("execution-test-secret"))
	adminUsername := fmt.Sprintf("exec_admin_%d", time.Now().UnixNano())
	admin, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: adminUsername, Password: "admin-pass-123", Name: "执行测试", Role: auth.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, admin.ID) })

	h := New(nil, users)
	h.SetExecutionService(execution)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))
	token := userTestLogin(t, r, adminUsername, "admin-pass-123")

	srv := httptest.NewServer(r)
	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/execution/ws"

	// Unauthenticated WebSocket handshake is rejected.
	if _, resp, err := websocket.DefaultDialer.Dial(wsBase, nil); err == nil {
		t.Fatal("expected unauthenticated websocket to fail")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated websocket status = %v", resp)
	}

	header := http.Header{"Authorization": {"Bearer " + token}}
	conn, _, err := websocket.DefaultDialer.Dial(wsBase, header)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	snapshot := readExecutionEvent(t, conn)
	if snapshot.Type != "snapshot" || len(snapshot.Intents) != 0 {
		t.Fatalf("initial snapshot = %+v", snapshot)
	}

	// Invalid input is rejected before touching the queue.
	w := userTestAdminRequest(t, r, http.MethodPost, "/api/execution/intents", token, map[string]any{
		"code": "abc", "side": "buy", "shares": 100, "price_mode": "limit", "limit_price": 12.3,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid create status=%d body=%s", w.Code, w.Body.String())
	}

	// Create pushes immediately over the existing connection.
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/execution/intents", token, map[string]any{
		"code": "600000", "name": "浦发银行", "side": "buy", "shares": 100,
		"price_mode": "limit", "limit_price": 12.3456, "reason": "测试策略",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create intent status=%d body=%s", w.Code, w.Body.String())
	}
	var created model.ExecutionIntent
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created intent: %v", err)
	}
	if created.ID <= 0 || created.Status != "pending" || created.LimitPrice == nil || *created.LimitPrice != 12.346 {
		t.Fatalf("created intent = %+v", created)
	}
	ev := readExecutionEvent(t, conn)
	if ev.Type != "intent" || ev.Intent == nil || ev.Intent.ID != created.ID || ev.Intent.Code != "600000" {
		t.Fatalf("create push event = %+v", ev)
	}

	// Agent acknowledgements flow back through the same WebSocket.
	acks := []struct {
		status string
		next   string
	}{
		{"received", "received"},
		{"filling", "filling"},
		{"filled", "filled"},
	}
	for _, ack := range acks {
		if err := conn.WriteJSON(map[string]any{
			"type": "ack", "intent_id": created.ID, "status": ack.status, "message": ack.status,
		}); err != nil {
			t.Fatalf("write ack %s: %v", ack.status, err)
		}
		updated := readExecutionEvent(t, conn)
		if updated.Type != "intent" || updated.Intent == nil || updated.Intent.ID != created.ID || updated.Intent.Status != ack.next {
			t.Fatalf("ack %s push = %+v", ack.status, updated)
		}
		if ack.status == "filled" && updated.Intent.CompletedAt == "" {
			t.Fatal("filled intent missing completed_at")
		}
	}

	// Listing returns the durable state and online agent count while connected.
	w = userTestAdminRequest(t, r, http.MethodGet, "/api/execution/intents?limit=20", token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	var listed executionIntentListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].Status != "filled" || listed.AgentOnline != 1 {
		t.Fatalf("listed = %+v", listed)
	}

	// A finished intent cannot be cancelled.
	w = userTestAdminRequest(t, r, http.MethodPost, fmt.Sprintf("/api/execution/intents/%d/cancel", created.ID), token, nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "invalid_state") {
		t.Fatalf("cancel finished status=%d body=%s", w.Code, w.Body.String())
	}

	// Active intent cancel pushes an update to the agent and is then terminal.
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/execution/intents", token, map[string]any{
		"code": "000001", "side": "sell", "shares": 200, "price_mode": "manual",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create second status=%d body=%s", w.Code, w.Body.String())
	}
	var second model.ExecutionIntent
	_ = json.Unmarshal(w.Body.Bytes(), &second)
	ev = readExecutionEvent(t, conn)
	if ev.Intent == nil || ev.Intent.ID != second.ID {
		t.Fatalf("second create push = %+v", ev)
	}
	w = userTestAdminRequest(t, r, http.MethodPost, fmt.Sprintf("/api/execution/intents/%d/cancel", second.ID), token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("cancel active status=%d body=%s", w.Code, w.Body.String())
	}
	ev = readExecutionEvent(t, conn)
	if ev.Intent == nil || ev.Intent.ID != second.ID || ev.Intent.Status != "cancelled" {
		t.Fatalf("cancel push = %+v", ev)
	}

	// Reconnect snapshot re-delivers unfinished intents.
	if err := conn.Close(); err != nil {
		t.Fatalf("close websocket: %v", err)
	}
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/execution/intents", token, map[string]any{
		"code": "300750", "side": "buy", "shares": 100, "price_mode": "limit", "limit_price": 180,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create third status=%d body=%s", w.Code, w.Body.String())
	}
	var third model.ExecutionIntent
	_ = json.Unmarshal(w.Body.Bytes(), &third)
	conn2, _, err := websocket.DefaultDialer.Dial(wsBase, header)
	if err != nil {
		t.Fatalf("redial websocket: %v", err)
	}
	defer conn2.Close()
	snapshot = readExecutionEvent(t, conn2)
	if snapshot.Type != "snapshot" || len(snapshot.Intents) != 1 || snapshot.Intents[0].ID != third.ID {
		t.Fatalf("reconnect snapshot = %+v", snapshot)
	}
}
