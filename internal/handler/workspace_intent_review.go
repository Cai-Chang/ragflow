package handler

import (
	"encoding/json"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	ws "ragflow/internal/workspace"
)

func (h *workspaceHandler) intentMessages(c *gin.Context) *gorm.DB {
	return h.db(c).Model(&ws.Message{}).
		Joins("JOIN eka_workspace_conversation AS wc ON wc.id = eka_workspace_message.conversation_id").
		Joins("JOIN eka_workspace_user AS wu ON wu.id = wc.user_id").
		Where("wu.org_id = ? AND eka_workspace_message.routing <> ?", h.org, "")
}
func (h *workspaceHandler) intentDecisions(c *gin.Context) {
	query := h.intentMessages(c)
	var total int64
	if workspaceFail(c, query.Count(&total).Error) {
		return
	}
	offset, limit := workspacePage(c, 20, 100)
	rows := []ws.Message{}
	if workspaceFail(c, h.intentMessages(c).Order("eka_workspace_message.created_at DESC,eka_workspace_message.id DESC").Offset(offset).Limit(limit).Find(&rows).Error) {
		return
	}
	items := []gin.H{}
	for _, row := range rows {
		var route ws.Routing
		if json.Unmarshal([]byte(row.Routing), &route) != nil {
			continue
		}
		var review ws.IntentReview
		var reviewed any
		if err := h.db(c).Where("message_id = ?", row.ID).First(&review).Error; err == nil {
			reviewed = review.Intent
		} else if err != gorm.ErrRecordNotFound {
			workspaceFail(c, err)
			return
		}
		items = append(items, gin.H{"id": row.ID, "query": row.Question, "decision": route.Decision, "trace": route, "reviewed_intent": reviewed, "created_at": row.CreatedAt})
	}
	c.JSON(200, gin.H{"items": items, "total": total})
}
func (h *workspaceHandler) reviewIntent(c *gin.Context) {
	var message ws.Message
	if workspaceFail(c, h.intentMessages(c).Where("eka_workspace_message.id = ?", c.Param("message")).First(&message).Error) {
		return
	}
	var req struct {
		Intent string `json:"intent"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if !ws.ValidIntent(req.Intent) {
		workspaceError(c, 400, "意图标签不正确")
		return
	}
	review := ws.IntentReview{MessageID: message.ID, ReviewerID: h.actor(c).ID, Intent: req.Intent, ReviewedAt: time.Now().UTC()}
	if workspaceFail(c, h.db(c).Save(&review).Error) {
		return
	}
	h.audit(c, h.actor(c), "intent.review", message.ID)
	c.Status(204)
}
func (h *workspaceHandler) intentTrainingData(c *gin.Context) {
	var messages []ws.Message
	if workspaceFail(c, h.intentMessages(c).Joins("JOIN eka_workspace_intent_review AS wr ON wr.message_id = eka_workspace_message.id").Where("wr.intent IN ?", []string{"greeting", "question", "summarize", "compare", "handoff", "out_of_scope"}).Order("eka_workspace_message.created_at").Find(&messages).Error) {
		return
	}
	c.Header("Content-Type", "application/x-ndjson; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=approved-intents.jsonl")
	encoder := json.NewEncoder(c.Writer)
	for _, message := range messages {
		var route ws.Routing
		if json.Unmarshal([]byte(message.Routing), &route) != nil {
			continue
		}
		var review ws.IntentReview
		if h.db(c).Where("message_id = ?", message.ID).First(&review).Error != nil {
			continue
		}
		if err := encoder.Encode(map[string]string{"text": route.Decision.Query, "label": review.Intent}); err != nil {
			return
		}
	}
}
