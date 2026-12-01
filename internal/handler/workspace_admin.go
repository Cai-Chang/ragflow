package handler

import (
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	ws "ragflow/internal/workspace"
)

func (h *workspaceHandler) users(c *gin.Context) {
	h.mutation.Lock()
	defer h.mutation.Unlock()
	if c.Request.Method == "GET" {
		rows := []ws.User{}
		if workspaceFail(c, h.db(c).Where("org_id = ?", h.org).Order("username").Find(&rows).Error) {
			return
		}
		c.JSON(200, rows)
		return
	}
	if c.Request.Method == "POST" {
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Role     string `json:"role"`
		}
		if !bindWorkspace(c, &req) {
			return
		}
		req.Username = strings.TrimSpace(req.Username)
		if req.Username == "" || len([]rune(req.Username)) > 100 || len(req.Password) < 12 || len(req.Password) > 72 || !workspaceRole(req.Role) {
			workspaceError(c, 400, "用户名不能为空，密码须为12至72字节，角色须有效")
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if workspaceFail(c, err) {
			return
		}
		u := ws.User{ID: common.GenerateToken(), OrgID: h.org, Username: req.Username, Password: string(hash), Role: req.Role, Active: true}
		var exists int64
		if workspaceFail(c, h.db(c).Model(&ws.User{}).Where("org_id = ? AND username = ?", h.org, req.Username).Count(&exists).Error) {
			return
		}
		if exists > 0 {
			workspaceError(c, 409, "用户名已存在")
			return
		}
		if workspaceFail(c, h.db(c).Create(&u).Error) {
			return
		}
		h.audit(c, h.actor(c), "user.create", u.ID)
		c.JSON(201, u)
		return
	}
	u, err := h.targetUser(c)
	if workspaceFail(c, err) {
		return
	}
	var req struct {
		Active *bool `json:"active"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if req.Active == nil || u.ID == h.actor(c).ID {
		workspaceError(c, 400, "不能禁用当前账号")
		return
	}
	if workspaceFail(c, h.db(c).Model(&u).Update("active", *req.Active).Error) {
		return
	}
	h.audit(c, h.actor(c), "user.active", u.ID)
	c.Status(204)
}
func workspaceRole(role string) bool {
	return role == "admin" || role == "employee" || role == "auditor"
}
func (h *workspaceHandler) targetUser(c *gin.Context) (ws.User, error) {
	var u ws.User
	err := h.db(c).Where("id = ? AND org_id = ?", c.Param("user"), h.org).First(&u).Error
	return u, err
}

func (h *workspaceHandler) departments(c *gin.Context) {
	h.mutation.Lock()
	defer h.mutation.Unlock()
	if c.Request.Method == "GET" {
		rows := []ws.Department{}
		if workspaceFail(c, h.db(c).Where("org_id = ?", h.org).Order("name").Find(&rows).Error) {
			return
		}
		c.JSON(200, rows)
		return
	}
	var req struct {
		Name     string `json:"name"`
		ParentID string `json:"parent_id"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" || len([]rune(req.Name)) > 100 {
		workspaceError(c, 400, "部门名称须为1至100字")
		return
	}
	d := ws.Department{ID: common.GenerateToken(), OrgID: h.org}
	if c.Request.Method == "PATCH" {
		d = ws.Department{}
		if workspaceFail(c, h.db(c).Where("id = ? AND org_id = ?", c.Param("department"), h.org).First(&d).Error) {
			return
		}
	}
	if workspaceFail(c, h.policy(c).ValidateParent(h.org, d.ID, req.ParentID)) {
		return
	}
	d.Name = strings.TrimSpace(req.Name)
	d.ParentID = req.ParentID
	if workspaceFail(c, h.db(c).Save(&d).Error) {
		return
	}
	h.audit(c, h.actor(c), "department.save", d.ID)
	c.JSON(200, d)
}
func (h *workspaceHandler) roles(c *gin.Context) {
	if c.Request.Method == "GET" {
		rows := []ws.Role{}
		if workspaceFail(c, h.db(c).Where("org_id = ?", h.org).Order("name").Find(&rows).Error) {
			return
		}
		c.JSON(200, rows)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" || len([]rune(req.Name)) > 100 {
		workspaceError(c, 400, "角色名称须为1至100字")
		return
	}
	r := ws.Role{ID: common.GenerateToken(), OrgID: h.org, Name: strings.TrimSpace(req.Name)}
	if workspaceFail(c, h.db(c).Create(&r).Error) {
		return
	}
	h.audit(c, h.actor(c), "role.create", r.ID)
	c.JSON(201, r)
}
func (h *workspaceHandler) userDepartment(c *gin.Context) {
	u, err := h.targetUser(c)
	if workspaceFail(c, err) {
		return
	}
	var req struct {
		DepartmentID string `json:"department_id"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if req.DepartmentID != "" {
		var d ws.Department
		if workspaceFail(c, h.db(c).Where("id = ? AND org_id = ?", req.DepartmentID, h.org).First(&d).Error) {
			return
		}
	}
	if workspaceFail(c, h.db(c).Model(&u).Update("department_id", req.DepartmentID).Error) {
		return
	}
	h.audit(c, h.actor(c), "user.department", u.ID)
	c.Status(204)
}
func (h *workspaceHandler) userRoles(c *gin.Context) {
	u, err := h.targetUser(c)
	if workspaceFail(c, err) {
		return
	}
	var req struct {
		RoleIDs []string `json:"role_ids"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if len(req.RoleIDs) > 50 {
		workspaceError(c, 400, "角色数量过多")
		return
	}
	seen := map[string]bool{}
	for _, id := range req.RoleIDs {
		if seen[id] {
			workspaceError(c, 400, "角色不能重复")
			return
		}
		seen[id] = true
		var role ws.Role
		if workspaceFail(c, h.db(c).Where("id = ? AND org_id = ?", id, h.org).First(&role).Error) {
			return
		}
	}
	err = h.db(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", u.ID).Delete(&ws.UserRole{}).Error; err != nil {
			return err
		}
		for _, id := range req.RoleIDs {
			if err := tx.Create(&ws.UserRole{UserID: u.ID, RoleID: id}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if workspaceFail(c, err) {
		return
	}
	h.audit(c, h.actor(c), "user.roles", u.ID)
	c.Status(204)
}
func (h *workspaceHandler) userBaseRole(c *gin.Context) {
	h.mutation.Lock()
	defer h.mutation.Unlock()
	u, err := h.targetUser(c)
	if workspaceFail(c, err) {
		return
	}
	var req struct {
		Role string `json:"role"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if !workspaceRole(req.Role) || u.ID == h.actor(c).ID {
		workspaceError(c, 400, "角色不正确或正在修改当前账号")
		return
	}
	if workspaceFail(c, h.db(c).Model(&u).Update("role", req.Role).Error) {
		return
	}
	h.audit(c, h.actor(c), "user.role", u.ID)
	c.Status(204)
}
func (h *workspaceHandler) userClearance(c *gin.Context) {
	u, err := h.targetUser(c)
	if workspaceFail(c, err) {
		return
	}
	var req struct {
		Value int `json:"value"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if req.Value < 0 || req.Value > 5 {
		workspaceError(c, 400, "许可等级须为0至5")
		return
	}
	if workspaceFail(c, h.db(c).Model(&u).Update("clearance", req.Value).Error) {
		return
	}
	h.audit(c, h.actor(c), "user.clearance", u.ID)
	c.Status(204)
}
func (h *workspaceHandler) validateSubject(c *gin.Context, kind, id string) error {
	switch kind {
	case "user":
		var u ws.User
		return h.db(c).Where("id = ? AND org_id = ?", id, h.org).First(&u).Error
	case "department":
		var d ws.Department
		return h.db(c).Where("id = ? AND org_id = ?", id, h.org).First(&d).Error
	case "role":
		var r ws.Role
		return h.db(c).Where("id = ? AND org_id = ?", id, h.org).First(&r).Error
	default:
		return errors.New("主体类型不正确")
	}
}
func (h *workspaceHandler) grants(c *gin.Context) {
	if _, err := h.policy(c).Library(h.actor(c), c.Param("kb"), "manage"); workspaceFail(c, err) {
		return
	}
	if c.Request.Method == "GET" {
		rows := []ws.Grant{}
		if workspaceFail(c, h.db(c).Where("library_id = ?", c.Param("kb")).Find(&rows).Error) {
			return
		}
		c.JSON(200, rows)
		return
	}
	var req ws.Grant
	if !bindWorkspace(c, &req) {
		return
	}
	req.LibraryID = c.Param("kb")
	if workspaceFail(c, h.validateSubject(c, req.SubjectType, req.SubjectID)) {
		return
	}
	if req.Permission == "none" {
		if workspaceFail(c, h.db(c).Where("library_id = ? AND subject_type = ? AND subject_id = ?", req.LibraryID, req.SubjectType, req.SubjectID).Delete(&ws.Grant{}).Error) {
			return
		}
	} else {
		if ws.Rank(req.Permission) == 0 {
			workspaceError(c, 400, "权限不正确")
			return
		}
		if workspaceFail(c, h.db(c).Save(&req).Error) {
			return
		}
	}
	h.audit(c, h.actor(c), "library.grant", req.LibraryID)
	c.Status(204)
}
func (h *workspaceHandler) members(c *gin.Context) {
	if _, err := h.policy(c).Library(h.actor(c), c.Param("kb"), "manage"); workspaceFail(c, err) {
		return
	}
	if c.Request.Method == "GET" {
		rows := []map[string]any{}
		var grants []ws.Grant
		if workspaceFail(c, h.db(c).Where("library_id = ? AND subject_type = ?", c.Param("kb"), "user").Find(&grants).Error) {
			return
		}
		for _, g := range grants {
			var u ws.User
			if err := h.db(c).Where("id = ? AND org_id = ?", g.SubjectID, h.org).First(&u).Error; err != nil {
				continue
			}
			rows = append(rows, map[string]any{"user_id": u.ID, "username": u.Username, "permission": g.Permission})
		}
		c.JSON(200, rows)
		return
	}
	var req struct {
		UserID     string `json:"user_id"`
		Permission string `json:"permission"`
	}
	if c.Request.Method == "DELETE" {
		req.UserID = c.Param("user")
		req.Permission = "none"
	} else if !bindWorkspace(c, &req) {
		return
	}
	if workspaceFail(c, h.validateSubject(c, "user", req.UserID)) {
		return
	}
	if req.Permission == "none" {
		if workspaceFail(c, h.db(c).Where("library_id = ? AND subject_type = ? AND subject_id = ?", c.Param("kb"), "user", req.UserID).Delete(&ws.Grant{}).Error) {
			return
		}
	} else {
		if ws.Rank(req.Permission) == 0 {
			workspaceError(c, 400, "权限不正确")
			return
		}
		if workspaceFail(c, h.db(c).Save(&ws.Grant{LibraryID: c.Param("kb"), SubjectType: "user", SubjectID: req.UserID, Permission: req.Permission}).Error) {
			return
		}
	}
	h.audit(c, h.actor(c), "library.member", c.Param("kb"))
	c.Status(204)
}
func (h *workspaceHandler) auditLogs(c *gin.Context) {
	u := h.actor(c)
	if u.Role != "admin" && u.Role != "auditor" {
		workspaceError(c, 403, "需要审计权限")
		return
	}
	query := h.db(c).Where("org_id = ?", h.org)
	for _, field := range []string{"actor_id", "resource_id"} {
		if value := c.Query(field); value != "" {
			query = query.Where(field+" = ?", value)
		}
	}
	if value := c.Query("since"); value != "" {
		if date, err := time.Parse("2006-01-02", value); err == nil {
			query = query.Where("created_at >= ?", date)
		} else {
			workspaceError(c, 400, "日期格式不正确")
			return
		}
	}
	if value := c.Query("until"); value != "" {
		if date, err := time.Parse("2006-01-02", value); err == nil {
			query = query.Where("created_at < ?", date.AddDate(0, 0, 1))
		} else {
			workspaceError(c, 400, "日期格式不正确")
			return
		}
	}
	rows := []ws.Audit{}
	if workspaceFail(c, query.Order("created_at DESC").Limit(500).Find(&rows).Error) {
		return
	}
	c.JSON(200, rows)
}
func (h *workspaceHandler) status(c *gin.Context) {
	model, err := service.NewModelFactory().NewDefaultChatModel(h.ownerContext(c))
	name := ""
	if err == nil && model.ModelName != nil {
		name = *model.ModelName
	}
	emb, embErr := service.NewModelFactory().ResolveDefaultInfo(h.ownerContext(c), entity.ModelTypeEmbedding)
	embedding := "未配置"
	if embErr == nil && emb != nil {
		embedding = emb.Name
	}
	c.JSON(200, gin.H{"model": gin.H{"enabled": err == nil, "name": name, "key_configured": err == nil}, "embedding": embedding, "backend": "RAGFlow Go", "limitations": []string{"意图分类仍需业务样本校准，评估管理尚未迁入"}})
}
