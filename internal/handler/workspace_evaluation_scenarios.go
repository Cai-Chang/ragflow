package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	ws "ragflow/internal/workspace"
)

type workspaceEvalScenario struct {
	History        []string `json:"history"`
	VersionIDs     []string `json:"version_ids"`
	TestUserID     string   `json:"test_user_id"`
	ExpectedDenial bool     `json:"expected_denial"`
	Terms          []string `json:"terms"`
}

func (h *workspaceHandler) resumeEvaluation(c *gin.Context) {
	var run ws.EvaluationRun
	if workspaceFail(c, h.db(c).Where("id = ? AND org_id = ?", c.Param("run"), h.org).First(&run).Error) {
		return
	}
	var snapshot workspaceEvaluationSnapshot
	if json.Unmarshal([]byte(run.Cases), &snapshot) != nil {
		workspaceError(c, 400, "评估快照损坏")
		return
	}
	for _, value := range snapshot.Cases {
		if _, err := h.frozenTargets(c, value.Targets); workspaceFail(c, err) {
			return
		}
	}
	err := h.db(c).Transaction(func(tx *gorm.DB) error {
		var task ws.Task
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind = ? AND payload = ? AND org_id = ?", "evaluation", run.ID, h.org).First(&task).Error; err != nil {
			return err
		}
		if task.State == "running" && task.LeaseUntil.After(time.Now().UTC()) {
			return errors.New("评估仍在停止，请稍后恢复")
		}
		var fresh ws.EvaluationRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", run.ID).First(&fresh).Error; err != nil {
			return err
		}
		if fresh.State != "cancelled" && fresh.State != "failed" {
			return errors.New("只能恢复已取消或失败的评估")
		}
		now := time.Now().UTC()
		if err := tx.Model(&task).Updates(map[string]any{"state": "pending", "attempts": 0, "lease_token": "", "lease_until": now, "available_at": now, "last_error": "", "updated_at": now}).Error; err != nil {
			return err
		}
		return tx.Model(&fresh).Updates(map[string]any{"state": "queued", "actor_id": h.actor(c).ID, "last_error": "", "updated_at": now}).Error
	})
	if workspaceFail(c, err) {
		return
	}
	h.audit(c, h.actor(c), "evaluation.resume", run.ID)
	c.Status(204)
}

func (h *workspaceHandler) validateEvaluationScenario(c *gin.Context, s workspaceEvalScenario) error {
	if len(s.History) > 6 || len(s.Terms) > 30 || (len(s.VersionIDs) != 0 && len(s.VersionIDs) != 2) {
		return errors.New("历史最多6轮、检查词最多30个；比较须选择两个版本")
	}
	for _, q := range s.History {
		if strings.TrimSpace(q) == "" || len([]rune(q)) > 2000 {
			return errors.New("历史问题长度不正确")
		}
	}
	for _, term := range s.Terms {
		if len([]rune(term)) > 200 {
			return errors.New("检查词过长")
		}
	}
	if s.TestUserID != "" {
		var u ws.User
		if err := h.db(c).Where("id = ? AND org_id = ? AND role = ? AND active = ?", s.TestUserID, h.org, "employee", true).First(&u).Error; err != nil {
			return errors.New("测试身份须为当前组织的启用员工")
		}
	}
	if s.ExpectedDenial && s.TestUserID == "" {
		return errors.New("权限拒绝题须指定测试员工")
	}
	return nil
}

func (h *workspaceHandler) evaluationMessage(c *gin.Context, runID string, req workspaceQuestion, route ws.Routing, answer string, cites []ws.Citation) (string, error) {
	if !h.evidenceAllowed(c, cites) || !h.routingContextAllowed(c, route) {
		return "", ws.ErrDenied
	}
	encoded, _ := json.Marshal(cites)
	routing, _ := json.Marshal(route)
	validation, _ := c.Get("workspace_validation")
	if report, ok := validation.(workspaceValidation); ok && len(cites) == 0 {
		report.Claims = []workspaceVerdict{}
		validation = report
	}
	v, _ := json.Marshal(validation)
	row := ws.Message{ID: common.GenerateToken(), ConversationID: req.ConversationID, Question: req.Query, Answer: answer, Evidence: string(encoded), Routing: string(routing), Validation: string(v), CreatedAt: time.Now().UTC()}
	err := h.db(c).Transaction(func(tx *gorm.DB) error {
		var conversation ws.Conversation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND user_id = ?", req.ConversationID, h.actor(c).ID).First(&conversation).Error; err != nil {
			return err
		}
		var run ws.EvaluationRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND state = ?", runID, "running").First(&run).Error; err != nil {
			return err
		}
		return tx.Create(&row).Error
	})
	return row.ID, err
}

func (h *workspaceHandler) runEvaluationScenario(ctx context.Context, admin ws.User, runID string, value workspaceCase, cfg ws.Configuration, generate bool) (workspaceEvaluationDetail, error) {
	detail := workspaceEvaluationDetail{CaseID: value.ID, Name: value.Name, Query: value.Query, Reference: value.Reference, CaseRevision: value.Revision, Expected: value.Expected, Targets: value.Targets, Retrieved: []string{}, RankingMetrics: ws.ScoreRanking(value.Expected, nil, cfg.TopK)}
	actor := admin
	if value.Scenario.TestUserID != "" {
		actor = ws.User{}
		if err := dao.DB.Where("id = ? AND org_id = ? AND active = ? AND role = ?", value.Scenario.TestUserID, h.org, true, "employee").First(&actor).Error; err != nil {
			return detail, ws.ErrDenied
		}
	}
	request, _ := http.NewRequestWithContext(ctx, "POST", "/workspace-evaluation", nil)
	c := &gin.Context{Request: request}
	c.Set("workspace_user", actor)
	c.Set("workspace_configuration", cfg)
	targets, err := h.frozenTargets(c, value.Targets)
	if value.Scenario.ExpectedDenial {
		passed := errors.Is(err, ws.ErrDenied)
		detail.AutomaticPassed = &passed
		detail.Expected = nil
		detail.RankingMetrics = ws.ScoreRanking(nil, nil, cfg.TopK)
		if !passed {
			return detail, errors.New("预期拒绝的权限场景未被拒绝")
		}
		return detail, nil
	}
	if err != nil {
		return detail, err
	}
	req := workspaceQuestion{Query: value.Query, KBID: value.KBID, DocumentID: value.DocumentID, VersionIDs: value.Scenario.VersionIDs}
	if generate || len(value.Scenario.History) > 0 {
		conversation := ws.Conversation{Kind: "evaluation", ID: common.GenerateToken(), UserID: actor.ID, Title: "评估 " + value.Name, CreatedAt: time.Now().UTC()}
		if err := h.db(c).Create(&conversation).Error; err != nil {
			return detail, err
		}
		req.ConversationID = conversation.ID
	}
	for _, question := range value.Scenario.History {
		history := req
		history.Query = question
		route, err := h.routeQuestion(c, history, targets)
		if err != nil {
			return detail, err
		}
		answer, cites, err := h.generate(c, history, targets, route)
		if err != nil {
			return detail, err
		}
		if _, err = h.evaluationMessage(c, runID, history, route, answer, cites); err != nil {
			return detail, err
		}
	}
	route, err := h.routeQuestion(c, req, targets)
	if err != nil {
		return detail, err
	}
	cites, err := h.retrieve(c, route.Decision.Query, targets)
	if err != nil {
		return detail, err
	}
	for _, cite := range cites {
		detail.Retrieved = append(detail.Retrieved, cite.ChunkID)
	}
	detail.RankingMetrics = ws.ScoreRanking(value.Expected, detail.Retrieved, cfg.TopK)
	if generate {
		c.Set("workspace_validation", nil)
		answer, cites, err := h.generate(c, req, targets, route)
		if err != nil {
			return detail, err
		}
		if _, err := h.frozenTargets(c, value.Targets); err != nil {
			return detail, err
		}
		id, err := h.evaluationMessage(c, runID, req, route, answer, cites)
		if err != nil {
			return detail, err
		}
		detail.Answer = answer
		detail.MessageID = id
		if len(value.Scenario.Terms) > 0 {
			passed := true
			normal := strings.ToLower(strings.Join(strings.Fields(answer), ""))
			for _, term := range value.Scenario.Terms {
				if !strings.Contains(normal, strings.ToLower(strings.Join(strings.Fields(term), ""))) {
					passed = false
				}
			}
			detail.AutomaticPassed = &passed
		}
	}
	return detail, nil
}
