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
