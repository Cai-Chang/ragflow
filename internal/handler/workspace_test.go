package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"ragflow/internal/dao"
	ws "ragflow/internal/workspace"
)

func setupWorkspaceHandler(t *testing.T) *workspaceHandler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(ws.Models()...); err != nil {
		t.Fatal(err)
	}
	previous := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previous; sqlDB, _ := db.DB(); _ = sqlDB.Close() })
	return &workspaceHandler{org: "org"}
}
func TestWorkspaceSessionsCannotUseNativeTokensAndCheckDisabledUsers(t *testing.T) {
	h := setupWorkspaceHandler(t)
	u := ws.User{ID: "u", OrgID: "org", Username: "employee", Active: true, Role: "employee"}
	if err := dao.DB.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&ws.Session{Hash: hashToken("workbench-session"), UserID: "u", ExpiresAt: time.Now().Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/me", h.authenticate, func(c *gin.Context) { c.JSON(200, h.actor(c)) })
	for _, tc := range []struct {
		token  string
		status int
	}{{"native-ragflow-token", 401}, {"workbench-session", 200}, {"", 401}} {
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		req.Header.Set("Authorization", "Bearer "+tc.token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("status=%d expected=%d", rec.Code, tc.status)
		}
		if rec.Code == 200 {
			var user map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &user)
			if _, ok := user["Password"]; ok {
				t.Fatal("password exposed")
			}
			if _, ok := user["password"]; ok {
				t.Fatal("password exposed")
			}
		}
	}
	if err := dao.DB.Model(&u).Update("active", false).Error; err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer workbench-session")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatal("disabled user kept session access")
	}
}
func TestWorkspaceVersionSelectionRejectsCrossDocumentIDsBeforeRetrieval(t *testing.T) {
	h := setupWorkspaceHandler(t)
	u := ws.User{ID: "admin", OrgID: "org", Active: true, Role: "admin"}
	for _, value := range []any{&ws.Library{ID: "kb", OrgID: "org"}, &ws.Document{ID: "d1", LibraryID: "kb"}, &ws.Document{ID: "d2", LibraryID: "kb"}, &ws.Version{ID: "foreign-version", DocumentID: "d2", VersionNo: 1}} {
		if err := dao.DB.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	c.Set("workspace_user", u)
	if _, err := h.targets(c, workspaceQuestion{KBID: "kb", DocumentID: "d1", VersionIDs: []string{"foreign-version", "other"}}); err == nil {
		t.Fatal("cross-document version comparison allowed")
	}
	if _, err := h.targets(c, workspaceQuestion{KBID: "kb", DocumentID: "d1", VersionIDs: []string{"same", "same"}}); err == nil {
		t.Fatal("duplicate versions allowed")
	}
}

func TestWorkspaceDepartmentUpdatePersistsAndRejectsCycle(t *testing.T) {
	h := setupWorkspaceHandler(t)
	for _, d := range []ws.Department{{ID: "parent", OrgID: "org", Name: "研发部"}, {ID: "child", OrgID: "org", Name: "算法组", ParentID: "parent"}} {
		if err := dao.DB.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("workspace_user", ws.User{ID: "admin", OrgID: "org", Role: "admin", Active: true})
	})
	router.PATCH("/departments/:department", h.departments)
	for _, tc := range []struct {
		body   string
		status int
	}{{`{"name":"新名称","parent_id":""}`, 200}, {`{"name":"新名称","parent_id":"child"}`, 400}} {
		req := httptest.NewRequest(http.MethodPatch, "/departments/parent", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}
	var d ws.Department
	if err := dao.DB.Where("id = ?", "parent").First(&d).Error; err != nil || d.Name != "新名称" || d.ParentID != "" {
		t.Fatalf("department update: %#v, %v", d, err)
	}
}

func TestWorkspaceIntentHistoryExcludesOtherScopeRevokedAndInheritedSources(t *testing.T) {
	h := setupWorkspaceHandler(t)
	u := ws.User{ID: "employee", OrgID: "org", Username: "reader", Role: "employee", Active: true}
	for _, value := range []any{&u, &ws.Library{ID: "kb-a", OrgID: "org"}, &ws.Library{ID: "kb-b", OrgID: "org"}, &ws.Document{ID: "doc-a", LibraryID: "kb-a"}, &ws.Document{ID: "doc-b", LibraryID: "kb-b"}, &ws.Version{ID: "va", DocumentID: "doc-a", VersionNo: 1}, &ws.Version{ID: "vb", DocumentID: "doc-b", VersionNo: 1}, &ws.Grant{LibraryID: "kb-a", SubjectType: "user", SubjectID: u.ID, Permission: "read"}, &ws.Grant{LibraryID: "kb-b", SubjectType: "user", SubjectID: u.ID, Permission: "read"}} {
		if err := dao.DB.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, item := range []struct {
		id, doc, version, query string
		contextVersions         []string
	}{{"a", "doc-a", "va", "海光7285参数", nil}, {"b", "doc-b", "vb", "另一份文档7291参数", nil}, {"inherited", "doc-b", "vb", "涉及其他库历史的追问", []string{"va"}}} {
		cites, _ := json.Marshal([]ws.Citation{{DocumentID: item.doc, VersionID: item.version, Content: "private"}})
		route, _ := json.Marshal(ws.Routing{Decision: ws.IntentDecision{Intent: "question", Query: item.query, Confidence: 1}, ContextVersions: item.contextVersions})
		if err := dao.DB.Create(&ws.Message{ID: item.id, ConversationID: "conv", Question: item.query, Answer: "answer", Evidence: string(cites), Routing: string(route), CreatedAt: time.Now().Add(time.Duration(i) * time.Second)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	c.Set("workspace_user", u)
	targets := []workspaceTarget{{Document: ws.Document{ID: "doc-b", LibraryID: "kb-b"}, Version: ws.Version{ID: "vb"}}}
	history, err := h.authorizedIntentHistory(c, "conv", targets)
	if err != nil || len(history) != 0 {
		t.Fatalf("must not resume an older topic through a foreign context: %#v %v", history, err)
	}
	if err := dao.DB.Where("id = ?", "inherited").Delete(&ws.Message{}).Error; err != nil {
		t.Fatal(err)
	}
	history, err = h.authorizedIntentHistory(c, "conv", targets)
	if err != nil || len(history) != 1 || history[0].Query != "另一份文档7291参数" {
		t.Fatalf("scope not respected: %#v %v", history, err)
	}
	emptyRoute, _ := json.Marshal(ws.Routing{Decision: ws.IntentDecision{Intent: "question", Query: "国内住宿标准", Confidence: 1}, ContextMode: "independent"})
	if err := dao.DB.Create(&ws.Message{ID: "empty-topic", ConversationID: "conv", Question: "国内住宿标准", Evidence: "[]", Routing: string(emptyRoute), CreatedAt: time.Now().Add(20 * time.Second)}).Error; err != nil {
		t.Fatal(err)
	}
	history, err = h.authorizedIntentHistory(c, "conv", targets)
	if err != nil || len(history) != 0 {
		t.Fatalf("unanswered new topic reused an older object: %#v %v", history, err)
	}
	if err := dao.DB.Where("id = ?", "empty-topic").Delete(&ws.Message{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Where("library_id = ?", "kb-b").Delete(&ws.Grant{}).Error; err != nil {
		t.Fatal(err)
	}
	history, err = h.authorizedIntentHistory(c, "conv", targets)
	if err != nil || len(history) != 0 {
		t.Fatalf("revoked history leaked: %#v %v", history, err)
	}
}
