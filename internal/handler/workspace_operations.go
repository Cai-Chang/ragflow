package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/storage"
	ws "ragflow/internal/workspace"
)

func (h *workspaceHandler) operationsLoop() {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for range tick.C {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if err := h.scanUploadIntents(ctx); err != nil {
			common.Warn("workspace orphan scan deferred")
		}
		if err := h.refreshTaskAlerts(ctx); err != nil {
			common.Warn("workspace task alert refresh deferred")
		}
		cancel()
	}
}
func (h *workspaceHandler) scanUploadIntents(ctx context.Context) error {
	var rows []ws.UploadIntent
	now := time.Now().UTC()
	if err := dao.DB.WithContext(ctx).Where("org_id = ? AND state IN ? AND lease_until < ?", h.org, []string{"uploading", "failed"}, now).Order("lease_until,id").Limit(100).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var fresh ws.UploadIntent
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", row.ID).First(&fresh).Error; err != nil {
				return err
			}
			if (fresh.State != "uploading" && fresh.State != "failed") || !fresh.LeaseUntil.Before(now) {
				return nil
			}
			var mapped int64
			if fresh.NativeID != "" {
				if err := tx.Model(&ws.Version{}).Where("id = ?", fresh.NativeID).Count(&mapped).Error; err != nil {
					return err
				}
			}
			if mapped > 0 {
				return tx.Model(&fresh).Update("state", "committed").Error
			}
			task := h.newTask("orphan", ws.Document{}, ws.Version{}, fresh.ID)
			if err := tx.Create(&task).Error; err != nil {
				return err
			}
			return tx.Model(&fresh).Updates(map[string]any{"state": "cleaning", "updated_at": now}).Error
		}); err != nil {
			return err
		}
	}
	return nil
}
func (h *workspaceHandler) cleanOrphan(ctx context.Context, task ws.Task) error {
	var row ws.UploadIntent
	if err := dao.DB.WithContext(ctx).Where("id = ? AND org_id = ?", task.Payload, h.org).First(&row).Error; err != nil {
		return err
	}
	if row.State == "cleaned" {
		return nil
	}
	if row.State != "cleaning" {
		return errors.New("孤儿任务状态已变化")
	}
	if row.Prefix != "eka-upload-"+row.ID {
		return errors.New("孤儿清理前缀不匹配")
	}
	var kb ws.Library
	if err := dao.DB.Where("id = ? AND org_id = ?", row.LibraryID, h.org).First(&kb).Error; err != nil {
		return ws.ErrDenied
	}
	var docs []entity.Document
	if err := dao.DB.Where("kb_id = ? AND created_by = ? AND location LIKE ?", kb.ID, h.org, row.Prefix+"/%").Find(&docs).Error; err != nil {
		return err
	}
	for _, doc := range docs {
		var mapped int64
		if err := dao.DB.Model(&ws.Version{}).Where("id = ?", doc.ID).Count(&mapped).Error; err != nil {
			return err
		}
		if mapped > 0 {
			return errors.New("检测到已关联版本，已阻止孤儿清理")
		}
		if err := h.doc.documentService.DeleteDocument(ctx, doc.ID); err != nil {
			return errors.New("孤儿原生文档清理失败")
		}
	}
	store := storage.GetStorageFactory().GetStorage()
	if store == nil {
		return errors.New("对象存储不可用")
	}
	keys, err := store.ListObjects(ctx, kb.ID)
	if err != nil {
		return errors.New("孤儿对象扫描暂不可用")
	}
	for _, key := range keys {
		if !strings.HasPrefix(key, row.Prefix+"/") {
			continue
		}
		// Check all native references, including file-manager and shared documents.
		var refs int64
		if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ? AND location = ?", kb.ID, key).Count(&refs).Error; err != nil {
			return err
		}
		if refs > 0 {
			return errors.New("孤儿对象仍有原生引用，已保护")
		}
		if err := dao.DB.Model(&entity.File{}).Joins("JOIN file2document f ON f.file_id = file.id").Where("file.tenant_id = ? AND file.location = ?", h.org, key).Count(&refs).Error; err != nil {
			return err
		}
		if refs > 0 {
			return errors.New("孤儿对象存在共享文件引用，已保护")
		}
		if err := store.Remove(ctx, kb.ID, key); err != nil {
			return errors.New("孤儿对象清理失败")
		}
		exists, err := store.ObjectExists(ctx, kb.ID, key)
		if err != nil || exists {
			return errors.New("孤儿对象删除验证失败")
		}
	}
	// Partial native inserts may leave file-manager rows without a document.
	var files []entity.File
	if err := dao.DB.Where("tenant_id = ? AND source_type = ? AND location LIKE ?", h.org, string(entity.FileSourceKnowledgebase), row.Prefix+"/%").Find(&files).Error; err != nil {
		return err
	}
	for _, file := range files {
		var refs int64
		if err := dao.DB.Model(&entity.File2Document{}).Where("file_id = ?", file.ID).Count(&refs).Error; err != nil {
			return err
		}
		if refs > 0 {
			return errors.New("孤儿文件仍有共享引用，已保护")
		}
		if err := dao.DB.Where("id = ?", file.ID).Delete(&entity.File{}).Error; err != nil {
			return err
		}
	}
	return dao.DB.Model(&row).Updates(map[string]any{"state": "cleaned", "updated_at": time.Now().UTC()}).Error
}
func (h *workspaceHandler) orphanScans(c *gin.Context) {
	if c.Request.Method == "POST" {
		if workspaceFail(c, h.scanUploadIntents(c.Request.Context())) {
			return
		}
		h.audit(c, h.actor(c), "orphan.scan", h.org)
		c.Status(204)
		return
	}
	var rows []ws.UploadIntent
	var total int64
	offset, limit := workspacePage(c, 20, 100)
	q := h.db(c).Model(&ws.UploadIntent{}).Where("org_id = ?", h.org)
	if workspaceFail(c, q.Count(&total).Error) || workspaceFail(c, q.Order("created_at DESC,id DESC").Offset(offset).Limit(limit).Find(&rows).Error) {
		return
	}
	c.JSON(200, gin.H{"items": rows, "total": total})
}
func (h *workspaceHandler) refreshTaskAlerts(ctx context.Context) error {
	var tasks []ws.Task
	now := time.Now().UTC()
	if err := dao.DB.WithContext(ctx).Where("org_id = ? AND state IN ?", h.org, []string{"dead", "retry", "running", "pending", "waiting"}).Find(&tasks).Error; err != nil {
		return err
	}
	firing := []string{}
	for _, task := range tasks {
		reason := ws.TaskFailureReason(task, now)
		if reason == "" {
			continue
		}
		hash := sha256.Sum256([]byte(task.ID + ":" + reason))
		id := hex.EncodeToString(hash[:])
		firing = append(firing, id)
		severity := "warning"
		if task.State == "dead" {
			severity = "critical"
		}
		alert := ws.TaskAlert{ID: id, OrgID: h.org, TaskID: task.ID, Reason: reason, Severity: severity, State: "firing", StartedAt: now, UpdatedAt: now}
		if err := dao.DB.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{"state": "firing", "updated_at": now, "severity": severity})}).Create(&alert).Error; err != nil {
			return err
		}
	}
	q := dao.DB.WithContext(ctx).Model(&ws.TaskAlert{}).Where("org_id = ? AND state = ?", h.org, "firing")
	if len(firing) > 0 {
		q = q.Where("id NOT IN ?", firing)
	}
	return q.Updates(map[string]any{"state": "resolved", "updated_at": now}).Error
}
func (h *workspaceHandler) taskAlerts(c *gin.Context) {
	if workspaceFail(c, h.refreshTaskAlerts(c.Request.Context())) {
		return
	}
	if c.Request.Method == "POST" {
		result := h.db(c).Model(&ws.TaskAlert{}).Where("id = ? AND org_id = ?", c.Param("alert"), h.org).Update("acknowledged", true)
		if workspaceFail(c, result.Error) {
			return
		}
		if result.RowsAffected == 0 {
			workspaceError(c, 404, "告警不存在")
			return
		}
		h.audit(c, h.actor(c), "task.alert.ack", c.Param("alert"))
		c.Status(204)
		return
	}
	var rows []ws.TaskAlert
	var total int64
	offset, limit := workspacePage(c, 20, 100)
	q := h.db(c).Model(&ws.TaskAlert{}).Where("org_id = ?", h.org)
	if c.Query("history") != "1" {
		q = q.Where("state = ?", "firing")
	}
	if workspaceFail(c, q.Count(&total).Error) || workspaceFail(c, q.Order("updated_at DESC,id DESC").Offset(offset).Limit(limit).Find(&rows).Error) {
		return
	}
	c.JSON(200, gin.H{"items": rows, "total": total})
}
func (h *workspaceHandler) taskHealth(c *gin.Context) {
	if workspaceFail(c, h.refreshTaskAlerts(c.Request.Context())) {
		return
	}
	var alerts int64
	if workspaceFail(c, h.db(c).Model(&ws.TaskAlert{}).Where("org_id = ? AND state = ?", h.org, "firing").Count(&alerts).Error) {
		return
	}
	c.JSON(200, gin.H{"healthy": alerts == 0, "firing": alerts})
}
