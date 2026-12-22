package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/whaeon/record/internal/auth"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/service"
)

func TestContactMessagesHTTPFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database := openUserTestDB(t)
	users := service.NewUserService(database)
	contact := service.NewContactService(database)
	authn := auth.NewCookie(database, []byte("contact-test-secret"))
	h := New(nil, users)
	h.SetContactService(contact)
	r := gin.New()
	h.RegisterPublic(r, authn)
	h.Register(r, auth.Middleware(authn), appdb.WithUserSchema(database))

	adminUsername := fmt.Sprintf("contact_admin_%d", time.Now().UnixNano())
	admin, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: adminUsername, Password: "admin-pass-123", Name: "Admin", Role: auth.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, admin.ID) })
	user, err := users.CreateUser(context.Background(), service.CreateUserInput{
		Username: fmt.Sprintf("contact_user_%d", time.Now().UnixNano()),
		Password: "user-pass-123", Name: "反馈用户", Role: auth.RoleUser,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() { cleanupTestUser(database, user.ID) })
	adminToken := userTestLogin(t, r, adminUsername, "admin-pass-123")
	userToken := userTestLogin(t, r, user.Username, "user-pass-123")

	// Guest feedback is accepted without login.
	w := userTestAdminRequest(t, r, http.MethodPost, "/api/contact/messages", "", map[string]string{
		"name": "游客甲", "contact": "guest@example.com", "category": "suggestion", "content": "希望增加桌面小组件",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("guest contact status=%d body=%s", w.Code, w.Body.String())
	}
	var guestMsg model.ContactMessage
	if err := json.Unmarshal(w.Body.Bytes(), &guestMsg); err != nil {
		t.Fatalf("decode guest contact: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM public.contact_messages WHERE id = $1`, guestMsg.ID)
	})
	if guestMsg.ID <= 0 || guestMsg.UserID != 0 || guestMsg.Status != "new" || guestMsg.Category != "suggestion" {
		t.Fatalf("unexpected guest message: %+v", guestMsg)
	}

	// Logged-in feedback attaches the current user.
	w = userTestAdminRequest(t, r, http.MethodPost, "/api/contact/messages", userToken, map[string]string{
		"category": "bug", "content": "回测页面在某个日期没有数据时体验不好",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("user contact status=%d body=%s", w.Code, w.Body.String())
	}
	var userMsg model.ContactMessage
	if err := json.Unmarshal(w.Body.Bytes(), &userMsg); err != nil {
		t.Fatalf("decode user contact: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM public.contact_messages WHERE id = $1`, userMsg.ID)
	})
	if userMsg.UserID != user.ID || userMsg.Username != user.Username || userMsg.Name != "反馈用户" {
		t.Fatalf("logged-in message missing user binding: %+v", userMsg)
	}

	// Invalid content and category are rejected.
	for _, body := range []map[string]string{
		{"category": "other", "content": "   "},
		{"category": "spam", "content": "hello"},
	} {
		if w := userTestAdminRequest(t, r, http.MethodPost, "/api/contact/messages", "", body); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid contact %v status=%d body=%s", body, w.Code, w.Body.String())
		}
	}

	// Normal users cannot access the admin management endpoints.
	if w := userTestAdminRequest(t, r, http.MethodGet, "/api/admin/contact/messages", userToken, nil); w.Code != http.StatusForbidden {
		t.Fatalf("normal user list contact status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodPut, fmt.Sprintf("/api/admin/contact/messages/%d", guestMsg.ID), userToken, map[string]string{"status": "read"}); w.Code != http.StatusForbidden {
		t.Fatalf("normal user update contact status=%d body=%s", w.Code, w.Body.String())
	}

	// Admin can filter, update status/note, and delete.
	w = userTestAdminRequest(t, r, http.MethodGet, "/api/admin/contact/messages?status=new&q="+user.Username, adminToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin list contact status=%d body=%s", w.Code, w.Body.String())
	}
	var list []model.ContactMessage
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode contact list: %v", err)
	}
	if len(list) != 1 || list[0].ID != userMsg.ID {
		t.Fatalf("filtered contact list = %+v", list)
	}
	w = userTestAdminRequest(t, r, http.MethodPut, fmt.Sprintf("/api/admin/contact/messages/%d", userMsg.ID), adminToken, map[string]string{
		"status": "resolved", "admin_note": "已记录，将在下一版处理",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("admin update contact status=%d body=%s", w.Code, w.Body.String())
	}
	var updated model.ContactMessage
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Status != "resolved" || updated.AdminNote != "已记录，将在下一版处理" {
		t.Fatalf("updated contact = %+v", updated)
	}
	if w := userTestAdminRequest(t, r, http.MethodDelete, fmt.Sprintf("/api/admin/contact/messages/%d", userMsg.ID), adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("admin delete contact status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userTestAdminRequest(t, r, http.MethodDelete, fmt.Sprintf("/api/admin/contact/messages/%d", userMsg.ID), adminToken, nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing contact delete status=%d body=%s", w.Code, w.Body.String())
	}
}
