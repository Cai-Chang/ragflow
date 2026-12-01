package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	ws "ragflow/internal/workspace"
)

// Workspace accounts have their own opaque sessions. They cannot authenticate
// to native RAGFlow routes. Only this server can invoke the backing owner scope.
type workspaceHandler struct {
	org           string
	doc           *DocumentHandler
	dataset       *DatasetsHandler
	chunk         *ChunkHandler
	mutation      sync.Mutex
	runs          sync.Map
	loginMu       sync.Mutex
	loginAttempts map[string][]time.Time
	oidc          *workspaceOIDC
}

func RegisterWorkspaceRoutes(engine *gin.Engine, doc *DocumentHandler, dataset *DatasetsHandler, chunk *ChunkHandler) {
	email := strings.TrimSpace(os.Getenv("EKA_WORKSPACE_OWNER_EMAIL"))
	if email == "" {
		return
	}
	var owner entity.User
	if err := dao.DB.Where("email = ?", email).First(&owner).Error; err != nil {
		panic("workspace backing owner is unavailable")
	}
	if err := dao.DB.AutoMigrate(ws.Models()...); err != nil {
		panic(err)
	}
	h := &workspaceHandler{org: owner.ID, doc: doc, dataset: dataset, chunk: chunk, loginAttempts: map[string][]time.Time{}}
	var oidcErr error
	h.oidc, oidcErr = newWorkspaceOIDC()
	if oidcErr != nil {
		panic(oidcErr)
	}
	var count int64
	if err := dao.DB.Model(&ws.User{}).Where("org_id = ?", owner.ID).Count(&count).Error; err != nil {
		panic(err)
	}
	if count == 0 {
		password := os.Getenv("EKA_WORKSPACE_ADMIN_PASSWORD")
		if password == "" {
			panic("EKA_WORKSPACE_ADMIN_PASSWORD is required to initialize the workbench")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			panic(err)
		}
		if err = dao.DB.Create(&ws.User{ID: common.GenerateToken(), OrgID: owner.ID, Username: "admin", Password: string(hash), Role: "admin", Active: true, Clearance: 5}).Error; err != nil {
			panic(err)
		}
	}
	if err := h.importOwnedDatasets(); err != nil {
		panic(err)
	}
	go h.taskLoop()
	go h.taskLoop()
	go h.operationsLoop()
	g := engine.Group("/api/v1/workspace")
	g.GET("/auth/config", h.authConfig)
	g.POST("/auth/login", h.login)
	g.Use(h.authenticate)
	g.GET("/auth/me", func(c *gin.Context) { c.JSON(200, h.actor(c)) })
	g.POST("/auth/logout", h.logout)
	g.GET("/knowledge-bases", h.libraries)
	g.POST("/knowledge-bases", h.createLibrary)
	g.PATCH("/knowledge-bases/:kb", h.updateLibrary)
	g.DELETE("/knowledge-bases/:kb", h.archiveLibrary)
	g.GET("/knowledge-bases/:kb/documents-page", h.documents)
	g.GET("/knowledge-bases/:kb/tags", h.tags)
	g.PUT("/knowledge-bases/:kb/tags", h.tags)
	g.GET("/knowledge-bases/:kb/members", h.members)
	g.POST("/knowledge-bases/:kb/members", h.members)
	g.DELETE("/knowledge-bases/:kb/members/:user", h.members)
	g.GET("/knowledge-bases/:kb/grants", h.grants)
	g.PUT("/knowledge-bases/:kb/grants", h.grants)
	g.POST("/documents/upload", h.upload)
	g.GET("/documents/:doc/versions", h.versions)
	g.GET("/documents/:doc/versions/:version/chunks", h.chunks)
	g.GET("/documents/:doc/versions/:version/file", h.download)
	g.POST("/documents/:doc/reindex", h.reindex)
	g.DELETE("/documents/:doc", h.deleteDocument)
	g.PUT("/documents/:doc/acl", h.documentRule)
	g.PUT("/documents/:doc/access-rules", h.documentRule)
	g.GET("/documents/:doc/access-rules", h.documentRules)
	g.PUT("/documents/:doc/classification", h.classification)
	g.GET("/ingestion-jobs/:job", h.job)
	g.POST("/search", h.search)
	g.GET("/citations/:citation", h.citation)
	g.GET("/conversations", h.conversations)
	g.POST("/conversations", h.conversations)
	g.PATCH("/conversations/:conversation", h.conversations)
	g.DELETE("/conversations/:conversation", h.conversations)
	g.GET("/conversations/:conversation/messages", h.messages)
	g.POST("/chat/completions", h.chat)
	g.POST("/agent-runs/:run/cancel", h.cancelRun)
	g.GET("/summary-runs", h.summaryRuns)
	g.POST("/summary-runs/:run/resume", h.summaryRuns)
	g.POST("/feedback", h.feedback)
	admin := g.Group("/admin", h.adminOnly)
	admin.GET("/users", h.users)
	admin.POST("/users", h.users)
	admin.PATCH("/users/:user", h.users)
	admin.PUT("/users/:user/department", h.userDepartment)
	admin.PUT("/users/:user/roles", h.userRoles)
	admin.PUT("/users/:user/base-role", h.userBaseRole)
	admin.PUT("/users/:user/clearance", h.userClearance)
	admin.PUT("/users/:user/oidc", h.bindOIDC)
	admin.GET("/departments", h.departments)
	admin.POST("/departments", h.departments)
	admin.PATCH("/departments/:department", h.departments)
	admin.GET("/roles", h.roles)
	admin.POST("/roles", h.roles)
	admin.GET("/status", h.status)
	admin.GET("/configuration", h.configure)
	admin.PUT("/configuration", h.configure)
	admin.POST("/model-connections", h.modelConnection)
	admin.PATCH("/model-connections/:instance", h.modelConnection)
	admin.POST("/model-test", h.testModel)
	admin.POST("/evidence-check", h.evidenceCheck)
	admin.GET("/tasks", h.tasks)
	admin.GET("/orphan-scans", h.orphanScans)
	admin.POST("/orphan-scans", h.orphanScans)
	admin.GET("/task-alerts", h.taskAlerts)
	admin.POST("/task-alerts/:alert/ack", h.taskAlerts)
	admin.GET("/task-health", h.taskHealth)
	admin.GET("/evaluation-cases", h.evaluationCases)
	admin.POST("/evaluation-cases", h.evaluationCases)
	admin.PATCH("/evaluation-cases/:case", h.evaluationCases)
	admin.DELETE("/evaluation-cases/:case", h.evaluationCases)
	admin.GET("/evaluation-runs", h.evaluationRuns)
	admin.POST("/evaluation-runs", h.evaluationRuns)
	admin.GET("/evaluation-runs/:run", h.evaluationRuns)
	admin.POST("/evaluation-runs/:run/cancel", h.evaluationRuns)
	admin.POST("/evaluation-runs/:run/resume", h.resumeEvaluation)
	admin.GET("/answer-reviews", h.answerReviews)
	admin.POST("/answer-reviews/:message", h.answerReviews)
	admin.POST("/tasks/:task/retry", h.tasks)
	admin.GET("/trash", h.trash)
	admin.POST("/trash/:doc/:action", h.trash)
	admin.GET("/intent-decisions", h.intentDecisions)
	admin.PUT("/intent-decisions/:message/review", h.reviewIntent)
	admin.GET("/intent-training-data", h.intentTrainingData)
	g.GET("/admin/audit-logs", h.auditLogs)
}

func (h *workspaceHandler) db(c *gin.Context) *gorm.DB {
	return dao.DB.WithContext(c.Request.Context())
}
func (h *workspaceHandler) policy(c *gin.Context) ws.Policy { return ws.Policy{DB: h.db(c)} }
func (h *workspaceHandler) actor(c *gin.Context) ws.User {
	return c.MustGet("workspace_user").(ws.User)
}
func (h *workspaceHandler) ownerContext(c *gin.Context) context.Context {
	return permission.WithIdentity(c.Request.Context(), h.org, h.org)
}
func workspaceError(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"message": message})
}
func workspaceFail(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ws.ErrDenied) || errors.Is(err, gorm.ErrRecordNotFound) {
		workspaceError(c, 403, ws.ErrDenied.Error())
	} else {
		workspaceError(c, 400, err.Error())
	}
	return true
}
func bindWorkspace(c *gin.Context, target any) bool {
	if err := c.ShouldBindJSON(target); err != nil {
		workspaceError(c, 400, "请求参数不正确")
		return false
	}
	return true
}
func (h *workspaceHandler) adminOnly(c *gin.Context) {
	if h.actor(c).Role != "admin" {
		workspaceError(c, 403, "需要管理员权限")
		return
	}
	c.Next()
}
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
func (h *workspaceHandler) authenticate(c *gin.Context) {
	parts := strings.Fields(c.GetHeader("Authorization"))
	if len(parts) != 2 || parts[0] != "Bearer" {
		workspaceError(c, 401, "请先登录")
		return
	}
	var session ws.Session
	sessionErr := gorm.ErrRecordNotFound
	if h.oidc == nil || os.Getenv("EKA_WORKSPACE_OIDC_LOCAL_LOGIN") == "1" {
		sessionErr = h.db(c).Where("hash = ? AND expires_at > ?", hashToken(parts[1]), time.Now()).First(&session).Error
	}
	if sessionErr != nil {
		if h.oidc == nil {
			workspaceError(c, 401, "登录已过期")
			return
		}
		subject, err := h.oidc.subject(c.Request.Context(), parts[1])
		if err != nil {
			workspaceError(c, 401, "企业登录校验失败")
			return
		}
		var identity ws.OIDCIdentity
		if h.db(c).Where("org_id = ? AND issuer = ? AND subject = ?", h.org, h.oidc.issuer, subject).First(&identity).Error != nil {
			workspaceError(c, 401, "企业账号尚未绑定，请联系管理员")
			return
		}
		session.UserID = identity.UserID
	}
	var user ws.User
	if h.db(c).Where("id = ? AND org_id = ? AND active = ?", session.UserID, h.org, true).First(&user).Error != nil {
		workspaceError(c, 401, "账号不可用")
		return
	}
	c.Set("workspace_user", user)
	c.Set("workspace_token", session.Hash)
	c.Next()
}
func (h *workspaceHandler) login(c *gin.Context) {
	if h.oidc != nil && os.Getenv("EKA_WORKSPACE_OIDC_LOCAL_LOGIN") != "1" {
		workspaceError(c, 403, "请通过企业身份服务登录")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if len(req.Password) > 72 || len(req.Username) > 100 {
		workspaceError(c, 400, "用户名或密码长度不正确")
		return
	}
	ip := c.ClientIP()
	now := time.Now()
	h.loginMu.Lock()
	attempts := h.loginAttempts[ip]
	recent := attempts[:0]
	for _, t := range attempts {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	blocked := len(recent) >= 10
	h.loginAttempts[ip] = append(recent, now)
	h.loginMu.Unlock()
	if blocked {
		workspaceError(c, http.StatusTooManyRequests, "尝试次数过多，请稍后再试")
		return
	}
	var user ws.User
	loadErr := h.db(c).Where("org_id = ? AND username = ? AND active = ?", h.org, req.Username, true).First(&user).Error
	valid, upgrade := ws.VerifyPassword(req.Password, user.Password)
	if loadErr != nil || !valid {
		workspaceError(c, 401, "用户名或密码不正确")
		return
	}
	if upgrade {
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if workspaceFail(c, err) || workspaceFail(c, h.db(c).Model(&user).Update("password", string(hash)).Error) {
			return
		}
	}
	h.loginMu.Lock()
	delete(h.loginAttempts, ip)
	h.loginMu.Unlock()
	token := common.GenerateToken() + common.GenerateToken()
	session := ws.Session{Hash: hashToken(token), UserID: user.ID, ExpiresAt: now.Add(12 * time.Hour)}
	if workspaceFail(c, h.db(c).Create(&session).Error) {
		return
	}
	h.audit(c, user, "auth.login", user.ID)
	c.JSON(200, gin.H{"access_token": token})
}
func (h *workspaceHandler) logout(c *gin.Context) {
	if workspaceFail(c, h.db(c).Where("hash = ?", c.MustGet("workspace_token")).Delete(&ws.Session{}).Error) {
		return
	}
	c.Status(204)
}
func (h *workspaceHandler) audit(c *gin.Context, u ws.User, action, id string) {
	err := h.db(c).Create(&ws.Audit{ID: common.GenerateToken(), OrgID: h.org, ActorID: u.ID, Username: u.Username, Action: action, ResourceID: id, CreatedAt: time.Now().UTC()}).Error
	if err != nil {
		common.Error("workspace audit failed", err)
	}
}
