package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"ragflow/internal/dao"
	ws "ragflow/internal/workspace"
)

func (h *workspaceHandler) summaryRuns(c *gin.Context) {
	if c.Request.Method == "GET" {
		var rows []ws.SummaryRun
		q := h.db(c).Where("org_id = ? AND user_id = ? AND EXISTS (SELECT 1 FROM eka_workspace_conversation c WHERE c.id = eka_workspace_summary_run.conversation_id)", h.org, h.actor(c).ID)
		if id := c.Query("conversation_id"); id != "" {
			if _, err := h.ownConversation(c, id); workspaceFail(c, err) {
				return
			}
			q = q.Where("conversation_id = ?", id)
		}
		if workspaceFail(c, q.Order("created_at DESC,id DESC").Limit(50).Find(&rows).Error) {
			return
		}
		c.JSON(200, rows)
		return
	}
	var row ws.SummaryRun
	if workspaceFail(c, h.db(c).Where("id = ? AND org_id = ? AND user_id = ?", c.Param("run"), h.org, h.actor(c).ID).First(&row).Error) {
		return
	}
	if _, err := h.ownConversation(c, row.ConversationID); workspaceFail(c, err) {
		return
	}
	var versions []string
	if json.Unmarshal([]byte(row.Targets), &versions) != nil {
		workspaceError(c, 400, "任务快照损坏")
		return
	}
	if _, err := h.frozenTargets(c, versions); workspaceFail(c, err) {
		return
	}
	err := h.db(c).Transaction(func(tx *gorm.DB) error {
		var task ws.Task
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind = ? AND payload = ? AND org_id = ?", "summary", row.ID, h.org).First(&task).Error; err != nil {
			return err
		}
		if task.State == "running" && task.LeaseUntil.After(time.Now().UTC()) {
			return errors.New("任务仍在停止，请稍后恢复")
		}
		var fresh ws.SummaryRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", row.ID).First(&fresh).Error; err != nil {
			return err
		}
		if fresh.State != "cancelled" && fresh.State != "failed" {
			return errors.New("只能恢复已取消或失败的任务")
		}
		now := time.Now().UTC()
		if err := tx.Model(&task).Updates(map[string]any{"state": "pending", "attempts": 0, "lease_token": "", "lease_until": now, "available_at": now, "last_error": "", "updated_at": now}).Error; err != nil {
			return err
		}
		return tx.Model(&fresh).Updates(map[string]any{"state": "queued", "progress": "已恢复，将复用已完成批次", "updated_at": now}).Error
	})
	if workspaceFail(c, err) {
		return
	}
	h.audit(c, h.actor(c), "summary.resume", row.ID)
	c.Status(204)
}

func (h *workspaceHandler) summaryChat(c *gin.Context, id string, req workspaceQuestion, targets []workspaceTarget, route ws.Routing) {
	cfg, err := h.configuration(c)
	if err == nil {
		versions := []string{}
		for _, target := range targets {
			versions = append(versions, target.Version.ID)
		}
		request, _ := json.Marshal(req)
		scope, _ := json.Marshal(versions)
		routing, _ := json.Marshal(route)
		configuration, _ := json.Marshal(cfg)
		now := time.Now().UTC()
		row := ws.SummaryRun{ID: id, OrgID: h.org, UserID: h.actor(c).ID, ConversationID: req.ConversationID, Question: req.Query, Request: string(request), Targets: string(scope), Routing: string(routing), Configuration: string(configuration), State: "queued", Progress: "全文总结已入队", CreatedAt: now, UpdatedAt: now}
		task := h.newTask("summary", ws.Document{}, ws.Version{}, id)
		row.TaskID = task.ID
		err = h.db(c).Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			return tx.Create(&task).Error
		})
	}
	var result ws.Message
	if err == nil {
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		last := ""
		for err == nil {
			var run ws.SummaryRun
			err = h.db(c).Where("id = ? AND user_id = ?", id, h.actor(c).ID).First(&run).Error
			if err != nil {
				break
			}
			if req.Stream && run.Progress != last {
				_ = workspaceEvent(c, "status", gin.H{"text": run.Progress})
				last = run.Progress
			}
			if run.State == "completed" {
				err = h.db(c).Where("id = ?", run.MessageID).First(&result).Error
				break
			}
			if run.State == "cancelled" || run.State == "failed" {
				err = errors.New("总结已停止，可在总结任务列表恢复")
				break
			}
			select {
			case <-c.Request.Context().Done():
				err = c.Request.Context().Err()
			case <-tick.C:
			}
		}
	}
	var cites []ws.Citation
	if err == nil {
		if json.Unmarshal([]byte(result.Evidence), &cites) != nil || !h.evidenceAllowed(c, cites) || !h.routingContextAllowed(c, route) {
			err = ws.ErrDenied
		}
	}
	if err == nil {
		_, err = h.ownConversation(c, req.ConversationID)
	}
	if err != nil {
		if req.Stream {
			_ = workspaceEvent(c, "error", gin.H{"message": err.Error()})
			_ = workspaceEvent(c, "message_end", gin.H{"id": id})
		} else {
			workspaceFail(c, err)
		}
		return
	}
	var validation, analysis any
	_ = json.Unmarshal([]byte(result.Validation), &validation)
	_ = json.Unmarshal([]byte(result.Analysis), &analysis)
	if req.Stream {
		_ = workspaceEvent(c, "routing", route)
		_ = workspaceEvent(c, "validation", validation)
		_ = workspaceEvent(c, "analysis", analysis)
		_ = workspaceEvent(c, "citations", cites)
		_ = workspaceEvent(c, "token", gin.H{"text": result.Answer})
		_ = workspaceEvent(c, "message_end", gin.H{"id": id})
	} else {
		c.JSON(200, gin.H{"id": id, "question": req.Query, "answer": result.Answer, "citations": cites, "routing": route, "validation": validation, "analysis": analysis})
	}
}

func (h *workspaceHandler) executeSummary(ctx context.Context, task ws.Task) (state string, err error) {
	var run ws.SummaryRun
	if err = dao.DB.Where("id = ? AND org_id = ?", task.Payload, h.org).First(&run).Error; err != nil {
		return "", err
	}
	if run.State == "cancelled" {
		return "cancelled", nil
	}
	if run.State == "completed" {
		return "succeeded", nil
	}
	var req workspaceQuestion
	var route ws.Routing
	var cfg ws.Configuration
	var versions []string
	if json.Unmarshal([]byte(run.Request), &req) != nil || json.Unmarshal([]byte(run.Targets), &versions) != nil || json.Unmarshal([]byte(run.Routing), &route) != nil || json.Unmarshal([]byte(run.Configuration), &cfg) != nil {
		return "", errors.New("全文任务快照损坏")
	}
	var actor ws.User
	if err = dao.DB.Where("id = ? AND org_id = ? AND active = ?", run.UserID, h.org, true).First(&actor).Error; err != nil {
		return "", ws.ErrDenied
	}
	request, _ := http.NewRequestWithContext(ctx, "POST", "/workspace-summary", nil)
	c := &gin.Context{Request: request}
	c.Set("workspace_user", actor)
	c.Set("workspace_configuration", cfg)
	if _, err = h.ownConversation(c, run.ConversationID); err != nil {
		return "", err
	}
	result := dao.DB.Model(&ws.SummaryRun{}).Where("id = ? AND state IN ?", run.ID, []string{"queued", "running"}).Updates(map[string]any{"state": "running", "updated_at": time.Now().UTC()})
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected == 0 {
		return "cancelled", nil
	}
	c.Set("workspace_progress", func(text string) {
		_ = dao.DB.Model(&ws.SummaryRun{}).Where("id = ? AND state = ?", run.ID, "running").Updates(map[string]any{"progress": text, "updated_at": time.Now().UTC()}).Error
	})
	defer func() {
		if err != nil {
			_ = dao.DB.Model(&ws.SummaryRun{}).Where("id = ? AND state = ?", run.ID, "running").Updates(map[string]any{"progress": "执行暂未完成，正在等待补偿重试", "updated_at": time.Now().UTC()}).Error
		}
	}()
	targets, err := h.frozenTargets(c, versions)
	if err != nil {
		return "", err
	}
	req.Query = route.Decision.Query
	answer, cites, err := h.summarizeFull(c, req, targets)
	if err != nil {
		return "", err
	}
	if !h.evidenceAllowed(c, cites) || !h.routingContextAllowed(c, route) {
		return "", ws.ErrDenied
	}
	if _, err = h.ownConversation(c, run.ConversationID); err != nil {
		return "", err
	}
	evidence, _ := json.Marshal(cites)
	validation, _ := c.Get("workspace_validation")
	if report, ok := validation.(workspaceValidation); ok && len(cites) == 0 {
		report.Claims = []workspaceVerdict{}
		validation = report
	}
	analysis, _ := c.Get("workspace_analysis")
	v, _ := json.Marshal(validation)
	a, _ := json.Marshal(analysis)
	message := ws.Message{ID: run.ID, ConversationID: run.ConversationID, Question: run.Question, Answer: answer, Evidence: string(evidence), Routing: run.Routing, Validation: string(v), Analysis: string(a), CreatedAt: time.Now().UTC()}
	state = "succeeded"
	err = dao.DB.Transaction(func(tx *gorm.DB) error {
		var conversation ws.Conversation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND user_id = ?", run.ConversationID, run.UserID).First(&conversation).Error; err != nil {
			return err
		}
		var lease ws.Task
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND state = ? AND lease_token = ?", task.ID, "running", task.LeaseToken).First(&lease).Error; err != nil {
			return err
		}
		var fresh ws.SummaryRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", run.ID).First(&fresh).Error; err != nil {
			return err
		}
		if fresh.State == "cancelled" {
			state = "cancelled"
			return nil
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&message).Error; err != nil {
			return err
		}
		return tx.Model(&fresh).Updates(map[string]any{"state": "completed", "message_id": message.ID, "progress": "全文总结已完成，原文证据已校验", "updated_at": time.Now().UTC()}).Error
	})
	return state, err
}
