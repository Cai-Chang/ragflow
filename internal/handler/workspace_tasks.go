package handler

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service/document"
	"ragflow/internal/storage"
	ws "ragflow/internal/workspace"
	"time"
)

type workspaceObject struct{ Bucket, Key, FileID string }
type workspacePurge struct {
	Objects []workspaceObject `json:"objects"`
}

func (h *workspaceHandler) newTask(kind string, d ws.Document, v ws.Version, payload string) ws.Task {
	now := time.Now().UTC()
	return ws.Task{ID: common.GenerateToken(), OrgID: h.org, DocumentID: d.ID, VersionID: v.ID, Kind: kind, State: "pending", AvailableAt: now, LeaseUntil: now, CreatedAt: now, UpdatedAt: now, Payload: payload}
}
func (h *workspaceHandler) purgeSnapshot(tx *gorm.DB, d ws.Document, v ws.Version) (string, error) {
	var files []entity.File
	err := tx.Model(&entity.File{}).Select("file.*").Joins("JOIN file2document f ON f.file_id = file.id").Where("f.document_id = ? AND file.tenant_id = ? AND file.source_type = ?", v.ID, h.org, string(entity.FileSourceKnowledgebase)).Find(&files).Error
	if err != nil {
		return "", err
	}
	payload := workspacePurge{}
	for _, f := range files {
		if f.Location != nil && *f.Location != "" {
			payload.Objects = append(payload.Objects, workspaceObject{d.LibraryID, *f.Location, f.ID})
		}
	}
	data, err := json.Marshal(payload)
	return string(data), err
}

func (h *workspaceHandler) taskLoop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		for i := 0; i < 5; i++ {
			task, ok, err := ws.ClaimTask(dao.DB, h.org, common.GenerateToken(), time.Now().UTC())
			if err != nil || !ok {
				break
			}
			h.executeTask(task)
		}
	}
}
func (h *workspaceHandler) executeTask(task ws.Task) {
	timeout := 90 * time.Second
	if task.Kind == "evaluation" || task.Kind == "summary" {
		timeout = 25 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ctx = permission.WithIdentity(ctx, h.org, h.org)
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if task.Kind == "summary" {
					var row ws.SummaryRun
					if dao.DB.Where("id = ?", task.Payload).First(&row).Error != nil || row.State == "cancelled" {
						cancel()
						return
					}
				}
				if task.Kind == "evaluation" {
					var row ws.EvaluationRun
					if dao.DB.Where("id = ?", task.Payload).First(&row).Error != nil || row.State == "cancelled" {
						cancel()
						return
					}
				}
				result := dao.DB.Model(&ws.Task{}).Where("id = ? AND state = ? AND lease_token = ?", task.ID, "running", task.LeaseToken).Update("lease_until", time.Now().UTC().Add(2*time.Minute))
				if result.Error != nil || result.RowsAffected == 0 {
					cancel()
					return
				}
			}
		}
	}()
	state := "succeeded"
	var err error
	var d ws.Document
	if task.Kind == "evaluation" {
		state, err = h.executeEvaluation(ctx, task)
	} else if task.Kind == "summary" {
		state, err = h.executeSummary(ctx, task)
	} else if task.Kind == "orphan" {
		err = h.cleanOrphan(ctx, task)
	} else if err = dao.DB.WithContext(ctx).Where("id = ?", task.DocumentID).First(&d).Error; err == nil {
		switch task.Kind {
		case "purge":
			if !d.Deleted {
				state = "cancelled"
				break
			}

			err = dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var fresh ws.Document
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", d.ID).First(&fresh).Error; err != nil {
					return err
				}
				if !fresh.Deleted {
					state = "cancelled"
					return nil
				}
				return tx.Model(&fresh).Update("purge_started", true).Error
			})
			if err == nil && state != "cancelled" {
				err = h.purgeVersion(ctx, task, d)
			}
		case "ingest":
			if d.Deleted {
				state = "cancelled"
				break
			}
			var native *document.DocumentResponse
			native, err = h.doc.documentService.GetDocumentByID(ctx, task.VersionID)
			if err != nil {
				break
			}
			status := workspaceVersionStatus(native)
			if time.Since(task.CreatedAt) > 30*time.Minute && task.Attempts == 0 && (status == "processing" || status == "queued") {
				_, _ = h.doc.documentService.Ingest(ctx, &document.IngestDocumentRequest{DocIDs: []string{task.VersionID}, Run: "0"})
				err = errors.New("入库超过30分钟，已请求停止并准备重试")
				break
			}
			if status == "published" && task.Payload != "rebuild" {
				break
			}
			if task.Payload == "rebuild" {
				_, err = h.doc.documentService.Ingest(ctx, &document.IngestDocumentRequest{DocIDs: []string{task.VersionID}, Run: "1", Delete: true})
				if err == nil {
					task.Payload = ""
					state = "waiting"
				}
				break
			}
			if status == "processing" || status == "queued" {
				_, err = h.doc.documentService.Ingest(ctx, &document.IngestDocumentRequest{DocIDs: []string{task.VersionID}, Run: "1"})
				if err == nil {
					state = "waiting"
				}
			} else if status == "failed" || status == "cancelled" {
				err = errors.New("原生入库任务失败，可在任务治理查看并重试")
				// Native ingestion skips active runs and retries terminal runs idempotently.
				if task.Attempts < 5 {
					_, retryErr := h.doc.documentService.Ingest(ctx, &document.IngestDocumentRequest{DocIDs: []string{task.VersionID}, Run: "1", Delete: true})
					if retryErr != nil {
						err = errors.New("入库重新提交失败")
					}
				}
			}
		default:
			err = errors.New("未知治理任务类型")
		}
	}

	if task.Kind == "summary" {
		var row ws.SummaryRun
		if dao.DB.Where("id = ?", task.Payload).First(&row).Error == nil && row.State == "cancelled" {
			state = "cancelled"
			err = nil
		}
	}
	if task.Kind == "evaluation" {
		var row ws.EvaluationRun
		if dao.DB.Where("id = ?", task.Payload).First(&row).Error == nil && row.State == "cancelled" {
			state = "cancelled"
			err = nil
		}
	}
	now := time.Now().UTC()
	updates := map[string]any{"state": state, "last_error": "", "payload": task.Payload, "updated_at": now, "lease_token": "", "lease_until": now, "available_at": now.Add(5 * time.Second)}
	if err != nil {
		attempt := task.Attempts + 1
		updates["attempts"] = attempt
		updates["last_error"] = err.Error()
		updates["available_at"] = now.Add(ws.RetryDelay(attempt))
		updates["state"] = "retry"
		if attempt >= 8 {
			updates["state"] = "dead"
		}
	}
	_ = dao.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&ws.Task{}).Where("id = ? AND state = ? AND lease_token = ?", task.ID, "running", task.LeaseToken).Updates(updates)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		if task.Kind == "summary" && updates["state"] == "dead" {
			return tx.Model(&ws.SummaryRun{}).Where("id = ? AND state <> ?", task.Payload, "cancelled").Updates(map[string]any{"state": "failed", "progress": "多次失败，可从总结任务恢复", "updated_at": now}).Error
		}
		if task.Kind == "evaluation" && updates["state"] == "dead" {
			return tx.Model(&ws.EvaluationRun{}).Where("id = ? AND state <> ?", task.Payload, "cancelled").Updates(map[string]any{"state": "failed", "last_error": "执行多次失败，请查看任务治理并重试", "updated_at": now}).Error
		}
		if task.Kind == "purge" && updates["state"] == "succeeded" {
			var remaining int64
			if err := tx.Model(&ws.Task{}).Where("document_id = ? AND kind = ? AND state NOT IN ?", task.DocumentID, "purge", []string{"succeeded", "cancelled"}).Count(&remaining).Error; err != nil {
				return err
			}
			if remaining == 0 {
				return tx.Model(&ws.Document{}).Where("id = ? AND deleted = ?", task.DocumentID, true).Update("purged", true).Error
			}
		}
		return nil
	})
}

func (h *workspaceHandler) purgeVersion(ctx context.Context, task ws.Task, d ws.Document) error {
	var payload workspacePurge
	if json.Unmarshal([]byte(task.Payload), &payload) != nil {
		return errors.New("清理记录损坏")
	}
	var count int64
	if err := dao.DB.WithContext(ctx).Model(&entity.Document{}).Where("id = ? AND kb_id = ?", task.VersionID, d.LibraryID).Count(&count).Error; err != nil {
		return errors.New("文档状态读取失败")
	}
	if count > 0 {
		if err := h.doc.documentService.DeleteDocument(ctx, task.VersionID); err != nil {
			return errors.New("RAGFlow文档或索引清理未完成")
		}
	}
	store := storage.GetStorageFactory().GetStorage()
	for _, object := range payload.Objects {
		var refs int64
		if err := dao.DB.Model(&entity.File2Document{}).Where("file_id = ? AND document_id <> ?", object.FileID, task.VersionID).Count(&refs).Error; err != nil {
			return errors.New("对象共享引用检查失败")
		}
		if refs > 0 {
			continue
		}
		if store == nil {
			return errors.New("对象存储未配置")
		}
		exists, err := store.ObjectExists(ctx, object.Bucket, object.Key)
		if err != nil {
			return errors.New("对象存储暂不可用")
		}
		if exists {
			if err = store.Remove(ctx, object.Bucket, object.Key); err != nil {
				return errors.New("原文件删除失败")
			}
		}
		exists, err = store.ObjectExists(ctx, object.Bucket, object.Key)
		if err != nil || exists {
			return errors.New("原文件清理未通过验证")
		}
		if err = dao.DB.Where("id = ? AND source_type = ?", object.FileID, string(entity.FileSourceKnowledgebase)).Delete(&entity.File{}).Error; err != nil {
			return errors.New("文件记录清理失败")
		}
	}
	if err := dao.DB.Where("document_id = ?", task.VersionID).Delete(&entity.File2Document{}).Error; err != nil {
		return err
	}
	return dao.DB.Where("version_id = ?", task.VersionID).Delete(&ws.AnalysisMemo{}).Error
}

func (h *workspaceHandler) tasks(c *gin.Context) {
	if c.Request.Method == "GET" {
		var rows []ws.Task
		var total int64
		query := h.db(c).Model(&ws.Task{}).Where("org_id = ?", h.org)
		if value := c.Query("state"); value != "" {
			query = query.Where("state = ?", value)
		}
		if value := c.Query("document_id"); value != "" {
			query = query.Where("document_id = ?", value)
		}
		offset, limit := workspacePage(c, 20, 100)
		if workspaceFail(c, query.Count(&total).Error) || workspaceFail(c, query.Order("created_at DESC,id DESC").Offset(offset).Limit(limit).Find(&rows).Error) {
			return
		}
		c.JSON(200, gin.H{"items": rows, "total": total})
		return
	}
	var task ws.Task
	if workspaceFail(c, h.db(c).Where("id = ? AND org_id = ?", c.Param("task"), h.org).First(&task).Error) {
		return
	}
	if task.State == "running" && time.Now().Before(task.LeaseUntil) {
		workspaceError(c, 409, "任务正在执行，请稍后再试")
		return
	}
	if task.State == "succeeded" || task.State == "cancelled" {
		workspaceError(c, 409, "已结束任务不能重复执行")
		return
	}
	result := h.db(c).Model(&ws.Task{}).Where("id = ? AND state = ? AND lease_token = ?", task.ID, task.State, task.LeaseToken).Updates(map[string]any{"state": "pending", "attempts": 0, "last_error": "", "available_at": time.Now().UTC(), "updated_at": time.Now().UTC()})
	if workspaceFail(c, result.Error) {
		return
	}
	if result.RowsAffected == 0 {
		workspaceError(c, 409, "任务状态已变化")
		return
	}
	h.audit(c, h.actor(c), "task.retry", task.ID)
	c.Status(204)
}

func (h *workspaceHandler) trash(c *gin.Context) {
	if c.Request.Method == "GET" {
		var rows []ws.Document
		var total int64
		q := h.db(c).Model(&ws.Document{}).Joins("JOIN eka_workspace_library k ON k.id = eka_workspace_document.library_id").Where("k.org_id = ? AND deleted = ?", h.org, true)
		offset, limit := workspacePage(c, 20, 100)
		if workspaceFail(c, q.Count(&total).Error) || workspaceFail(c, q.Select("eka_workspace_document.*").Order("deleted_at DESC").Offset(offset).Limit(limit).Find(&rows).Error) {
			return
		}
		c.JSON(200, gin.H{"items": rows, "total": total})
		return
	}
	if c.Param("action") != "purge" && c.Param("action") != "restore" {
		workspaceError(c, 400, "操作不正确")
		return
	}
	err := h.db(c).Transaction(func(tx *gorm.DB) error {
		var d ws.Document
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND deleted = ?", c.Param("doc"), true).First(&d).Error; err != nil {
			return err
		}
		var kb ws.Library
		if err := tx.Where("id = ? AND org_id = ?", d.LibraryID, h.org).First(&kb).Error; err != nil {
			return ws.ErrDenied
		}
		if d.Purged {
			return errors.New("原件及索引已清理，不能恢复")
		}
		var tasks []ws.Task
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("document_id = ? AND kind = ?", d.ID, "purge").Find(&tasks).Error; err != nil {
			return err
		}
		if c.Param("action") == "purge" {
			if len(tasks) == 0 {
				return errors.New("该历史删除记录没有清理快照，不能安全执行；请重新恢复后删除")
			}
			return tx.Model(&ws.Task{}).Where("document_id = ? AND kind = ? AND state IN ?", d.ID, "purge", []string{"pending", "retry", "dead"}).Updates(map[string]any{"state": "pending", "attempts": 0, "available_at": time.Now().UTC()}).Error
		}
		if d.PurgeStarted {
			return errors.New("物理清理已开始，不能恢复，请等待补偿任务完成")
		}
		for _, task := range tasks {
			if task.State == "running" || task.State == "succeeded" {
				return errors.New("版本清理已开始或部分版本已清理，不能恢复")
			}
		}
		if err := tx.Model(&ws.Task{}).Where("document_id = ? AND kind = ?", d.ID, "purge").Updates(map[string]any{"state": "cancelled", "updated_at": time.Now().UTC()}).Error; err != nil {
			return err
		}
		return tx.Model(&d).Updates(map[string]any{"deleted": false, "deleted_at": nil}).Error
	})
	if workspaceFail(c, err) {
		return
	}
	h.audit(c, h.actor(c), "document."+c.Param("action"), c.Param("doc"))
	c.Status(204)
}
