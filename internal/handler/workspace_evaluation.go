package handler

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"net/http"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
	ws "ragflow/internal/workspace"
	"strings"
	"time"
)

type workspaceCase struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	KBID       string   `json:"kb_id"`
	DocumentID string   `json:"document_id"`
	Query      string   `json:"query"`
	Expected   []string `json:"expected_chunks"`
	Reference  string   `json:"reference"`
	Revision   int      `json:"revision"`
	Targets    []string `json:"targets,omitempty"`
}

func caseView(row ws.EvaluationCase) workspaceCase {
	expected := []string{}
	_ = json.Unmarshal([]byte(row.ExpectedChunks), &expected)
	return workspaceCase{ID: row.ID, Name: row.Name, KBID: row.KBID, DocumentID: row.DocumentID, Query: row.Query, Expected: expected, Reference: row.Reference, Revision: row.Revision}
}

type workspaceEvaluationSnapshot struct {
	Cases           []workspaceCase `json:"cases"`
	GenerateAnswers bool            `json:"generate_answers"`
}
type workspaceEvaluationDetail struct {
	CaseID       string   `json:"case_id"`
	Reference    string   `json:"reference"`
	CaseRevision int      `json:"case_revision"`
	Name         string   `json:"name"`
	Query        string   `json:"query"`
	Expected     []string `json:"expected_chunks"`
	Retrieved    []string `json:"retrieved"`
	ws.RankingMetrics
	Error      string        `json:"error,omitempty"`
	Answer     string        `json:"answer,omitempty"`
	Citations  []ws.Citation `json:"-"`
	Targets    []string      `json:"targets"`
	DurationMS int64         `json:"duration_ms"`
}

func (h *workspaceHandler) evaluationCases(c *gin.Context) {
	if c.Request.Method == "GET" {
		q := h.db(c).Model(&ws.EvaluationCase{}).Where("org_id = ?", h.org)
		if text := c.Query("q"); text != "" {
			q = q.Where("name LIKE ? OR query LIKE ?", "%"+text+"%", "%"+text+"%")
		}
		var total int64
		var rows []ws.EvaluationCase
		offset, limit := workspacePage(c, 20, 100)
		if workspaceFail(c, q.Count(&total).Error) || workspaceFail(c, q.Order("created_at DESC,id DESC").Offset(offset).Limit(limit).Find(&rows).Error) {
			return
		}
		out := []workspaceCase{}
		for _, row := range rows {
			out = append(out, caseView(row))
		}
		c.JSON(200, gin.H{"items": out, "total": total})
		return
	}
	var current ws.EvaluationCase
	if c.Param("case") != "" {
		if workspaceFail(c, h.db(c).Where("id = ? AND org_id = ?", c.Param("case"), h.org).First(&current).Error) {
			return
		}
	}
	if c.Request.Method == "DELETE" {
		if workspaceFail(c, h.db(c).Delete(&current).Error) {
			return
		}
		h.audit(c, h.actor(c), "evaluation.case.delete", current.ID)
		c.Status(204)
		return
	}
	var req workspaceCase
	if !bindWorkspace(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Query = strings.TrimSpace(req.Query)
	if req.Name == "" || len([]rune(req.Name)) > 120 || req.Query == "" || len([]rune(req.Query)) > 2000 || len(req.Expected) > 50 || len([]rune(req.Reference)) > 10000 {
		workspaceError(c, 400, "评估题字段或长度不正确")
		return
	}
	targets, err := h.targets(c, workspaceQuestion{KBID: req.KBID, DocumentID: req.DocumentID})
	if workspaceFail(c, err) {
		return
	}
	if req.KBID == "" {
		workspaceError(c, 400, "请选择知识库")
		return
	}
	allowed := map[string]workspaceTarget{}
	for _, target := range targets {
		allowed[target.Version.ID] = target
	}
	seen := map[string]bool{}
	expected := []string{}
	for _, id := range req.Expected {
		parts := strings.SplitN(id, ".", 2)
		if len(parts) != 2 {
			workspaceError(c, 400, "相关切片ID须为版本ID.切片ID")
			return
		}
		target, ok := allowed[parts[0]]
		if !ok {
			workspaceError(c, 403, "相关切片不属于授权的当前评估范围")
			return
		}
		if _, err := h.chunk.chunkService.Get(h.ownerContext(c), &service.GetChunkRequest{DatasetID: target.Document.LibraryID, DocumentID: target.Version.ID, ChunkID: parts[1]}); workspaceFail(c, err) {
			return
		}
		if !seen[id] {
			seen[id] = true
			expected = append(expected, id)
		}
	}
	data, _ := json.Marshal(expected)
	now := time.Now().UTC()
	row := ws.EvaluationCase{ID: current.ID, OrgID: h.org, Name: req.Name, KBID: req.KBID, DocumentID: req.DocumentID, Query: req.Query, Reference: req.Reference, ExpectedChunks: string(data), Revision: current.Revision + 1, CreatedAt: current.CreatedAt, UpdatedAt: now}
	if row.ID == "" {
		row.ID = common.GenerateToken()
		row.CreatedAt = now
		if workspaceFail(c, h.db(c).Create(&row).Error) {
			return
		}
	} else {
		if req.Revision != current.Revision {
			workspaceError(c, 409, "评估题版本冲突，请刷新")
			return
		}
		result := h.db(c).Model(&ws.EvaluationCase{}).Where("id = ? AND revision = ?", current.ID, current.Revision).Select("*").Updates(&row)
		if workspaceFail(c, result.Error) {
			return
		}
		if result.RowsAffected == 0 {
			workspaceError(c, 409, "评估题版本冲突")
			return
		}
	}
	h.audit(c, h.actor(c), "evaluation.case.save", row.ID)
	c.JSON(200, caseView(row))
}

func (h *workspaceHandler) evaluationRuns(c *gin.Context) {
	if c.Request.Method == "GET" && c.Param("run") == "" {
		var rows []ws.EvaluationRun
		var total int64
		offset, limit := workspacePage(c, 10, 100)
		q := h.db(c).Model(&ws.EvaluationRun{}).Where("org_id = ?", h.org)
		if workspaceFail(c, q.Count(&total).Error) || workspaceFail(c, q.Order("created_at DESC,id DESC").Offset(offset).Limit(limit).Find(&rows).Error) {
			return
		}
		items := []gin.H{}
		for _, row := range rows {
			items = append(items, h.evaluationRunView(c, row, false))
		}
		c.JSON(200, gin.H{"items": items, "total": total})
		return
	}
	if c.Param("run") != "" {
		var run ws.EvaluationRun
		if workspaceFail(c, h.db(c).Where("id = ? AND org_id = ?", c.Param("run"), h.org).First(&run).Error) {
			return
		}
		if c.Request.Method == "GET" {
			c.JSON(200, h.evaluationRunView(c, run, true))
			return
		}
		if run.State != "queued" && run.State != "running" {
			workspaceError(c, 409, "运行已经结束")
			return
		}
		if workspaceFail(c, h.db(c).Model(&run).Update("state", "cancelled").Error) {
			return
		}
		h.audit(c, h.actor(c), "evaluation.cancel", run.ID)
		c.Status(204)
		return
	}
	var req struct {
		CaseIDs         []string `json:"case_ids"`
		GenerateAnswers bool     `json:"generate_answers"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	q := h.db(c).Where("org_id = ?", h.org)
	if len(req.CaseIDs) > 0 {
		q = q.Where("id IN ?", req.CaseIDs)
	}
	var rows []ws.EvaluationCase
	if workspaceFail(c, q.Order("id").Limit(501).Find(&rows).Error) {
		return
	}
	if len(rows) == 0 || len(rows) > 500 {
		workspaceError(c, 400, "每次请选择1至500道评估题")
		return
	}
	if len(req.CaseIDs) > 0 {
		unique := map[string]bool{}
		for _, id := range req.CaseIDs {
			unique[id] = true
		}
		if len(unique) != len(rows) {
			workspaceError(c, 403, "部分评估题不可访问")
			return
		}
	}
	cfg, err := h.configuration(c)
	if workspaceFail(c, err) {
		return
	}
	snapshot := workspaceEvaluationSnapshot{GenerateAnswers: req.GenerateAnswers}
	for _, row := range rows {
		value := caseView(row)
		targets, err := h.targets(c, workspaceQuestion{KBID: row.KBID, DocumentID: row.DocumentID})
		if workspaceFail(c, err) {
			return
		}
		for _, target := range targets {
			value.Targets = append(value.Targets, target.Version.ID)
		}
		snapshot.Cases = append(snapshot.Cases, value)
	}
	cases, _ := json.Marshal(snapshot)
	config, _ := json.Marshal(cfg)
	now := time.Now().UTC()
	run := ws.EvaluationRun{ID: common.GenerateToken(), OrgID: h.org, ActorID: h.actor(c).ID, State: "queued", Cases: string(cases), Configuration: string(config), Metrics: "{}", Details: "[]", CreatedAt: now, UpdatedAt: now}
	task := h.newTask("evaluation", ws.Document{}, ws.Version{}, run.ID)
	err = h.db(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&run).Error; err != nil {
			return err
		}
		return tx.Create(&task).Error
	})
	if workspaceFail(c, err) {
		return
	}
	h.audit(c, h.actor(c), "evaluation.start", run.ID)
	c.JSON(201, h.evaluationRunView(c, run, true))
}

func (h *workspaceHandler) evaluationRunView(c *gin.Context, run ws.EvaluationRun, includeDetails bool) gin.H {
	var cfg ws.Configuration
	_ = json.Unmarshal([]byte(run.Configuration), &cfg)
	var metrics ws.RankingMetrics
	_ = json.Unmarshal([]byte(run.Metrics), &metrics)
	details := []workspaceEvaluationDetail{}
	if includeDetails {
		_ = json.Unmarshal([]byte(run.Details), &details)
		for i := range details {
			if _, err := h.frozenTargets(c, details[i].Targets); err != nil {
				details[i].Answer = "来源权限或状态已变化，当前不可查看"
				details[i].Retrieved = nil
				details[i].Expected = nil
				details[i].Reference = "来源权限或状态已变化，当前不可查看"
			}
		}
	}
	return gin.H{"id": run.ID, "state": run.State, "created_at": run.CreatedAt, "updated_at": run.UpdatedAt, "metrics": metrics, "details": details, "configuration": cfg, "error": run.LastError}
}
func (h *workspaceHandler) frozenTargets(c *gin.Context, ids []string) ([]workspaceTarget, error) {
	out := []workspaceTarget{}
	for _, id := range ids {
		var v ws.Version
		if err := h.db(c).Where("id = ?", id).First(&v).Error; err != nil {
			return nil, err
		}
		d, err := h.policy(c).Document(h.actor(c), v.DocumentID, "read")
		if err != nil {
			return nil, err
		}
		native, err := h.nativeVersion(c, v)
		if err != nil {
			return nil, err
		}
		if workspaceVersionStatus(native) != "published" {
			return nil, errors.New("评估版本不可用")
		}
		out = append(out, workspaceTarget{d, v})
	}
	return out, nil
}

func (h *workspaceHandler) executeEvaluation(ctx context.Context, task ws.Task) (string, error) {
	var run ws.EvaluationRun
	if err := dao.DB.Where("id = ? AND org_id = ?", task.Payload, h.org).First(&run).Error; err != nil {
		return "", err
	}
	if run.State == "cancelled" {
		return "cancelled", nil
	}
	if run.State == "completed" {
		return "succeeded", nil
	}
	var cfg ws.Configuration
	var snapshot workspaceEvaluationSnapshot
	if json.Unmarshal([]byte(run.Configuration), &cfg) != nil || json.Unmarshal([]byte(run.Cases), &snapshot) != nil {
		return "", errors.New("评估快照损坏")
	}
	details := []workspaceEvaluationDetail{}
	if json.Unmarshal([]byte(run.Details), &details) != nil {
		return "", errors.New("评估检查点损坏")
	}
	if err := dao.DB.Model(&run).Where("state <> ?", "cancelled").Update("state", "running").Error; err != nil {
		return "", err
	}
	for _, value := range snapshot.Cases {
		done := false
		for _, d := range details {
			if d.CaseID == value.ID {
				done = true
				break
			}
		}
		if done {
			continue
		}
		var fresh ws.EvaluationRun
		if err := dao.DB.Where("id = ?", run.ID).First(&fresh).Error; err != nil {
			return "", err
		}
		if fresh.State == "cancelled" {
			return "cancelled", nil
		}
		var actor ws.User
		if dao.DB.Where("id = ? AND org_id = ? AND active = ? AND role = ?", run.ActorID, h.org, true, "admin").First(&actor).Error != nil {
			return "", errors.New("评估发起人的管理权限已失效")
		}
		request, _ := http.NewRequestWithContext(ctx, "POST", "/workspace-evaluation", nil)
		c := &gin.Context{Request: request}
		c.Set("workspace_user", actor)
		c.Set("workspace_configuration", cfg)
		start := time.Now()
		detail := workspaceEvaluationDetail{CaseID: value.ID, Reference: value.Reference, CaseRevision: value.Revision, Name: value.Name, Query: value.Query, Expected: value.Expected, Targets: value.Targets, Retrieved: []string{}}
		targets, err := h.frozenTargets(c, value.Targets)
		if err == nil {
			var cites []ws.Citation
			cites, err = h.retrieve(c, value.Query, targets)
			if err == nil {
				for _, cite := range cites {
					detail.Retrieved = append(detail.Retrieved, cite.ChunkID)
				}
			}
		}
		detail.RankingMetrics = ws.ScoreRanking(value.Expected, detail.Retrieved, cfg.TopK)
		if err == nil && snapshot.GenerateAnswers {
			req := workspaceQuestion{Query: value.Query, KBID: value.KBID, DocumentID: value.DocumentID}
			// Independent evaluation cases never inherit conversation context.
			route, routeErr := h.routeQuestion(c, req, targets)
			err = routeErr
			if err == nil {
				detail.Answer, detail.Citations, err = h.generate(c, req, targets, route)
				if err == nil && !h.evidenceAllowed(c, detail.Citations) {
					err = ws.ErrDenied
				}
			}
		}
		if _, permissionErr := h.frozenTargets(c, value.Targets); permissionErr != nil {
			err = permissionErr
			detail.Answer = ""
			detail.Retrieved = []string{}
			detail.RankingMetrics = ws.ScoreRanking(value.Expected, nil, cfg.TopK)
		}
		if err != nil {
			detail.Error = "该题执行失败或来源已不可访问"
			detail.Errors = 1
		}
		detail.DurationMS = time.Since(start).Milliseconds()
		details = append(details, detail)
		scores := []ws.RankingMetrics{}
		for _, d := range details {
			scores = append(scores, d.RankingMetrics)
		}
		metrics, _ := json.Marshal(ws.AverageMetrics(scores))
		data, _ := json.Marshal(details)
		result := dao.DB.Model(&ws.EvaluationRun{}).Where("id = ? AND state = ?", run.ID, "running").Updates(map[string]any{"details": string(data), "metrics": string(metrics), "updated_at": time.Now().UTC()})
		if result.Error != nil {
			return "", result.Error
		}
		if result.RowsAffected == 0 {
			return "cancelled", nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}
	err := dao.DB.Model(&ws.EvaluationRun{}).Where("id = ? AND state = ?", run.ID, "running").Updates(map[string]any{"state": "completed", "updated_at": time.Now().UTC()}).Error
	return "succeeded", err
}

func (h *workspaceHandler) answerReviews(c *gin.Context) {
	query := h.db(c).Table("eka_workspace_message AS m").Joins("JOIN eka_workspace_conversation v ON v.id = m.conversation_id").Joins("JOIN eka_workspace_user u ON u.id = v.user_id").Where("u.org_id = ?", h.org)
	if c.Request.Method == "POST" {
		var row ws.Message
		if workspaceFail(c, query.Select("m.*").Where("m.id = ?", c.Param("message")).First(&row).Error) {
			return
		}
		var cites []ws.Citation
		var route ws.Routing
		_ = json.Unmarshal([]byte(row.Routing), &route)
		if json.Unmarshal([]byte(row.Evidence), &cites) != nil || !h.evidenceAllowed(c, cites) || !h.routingContextAllowed(c, route) {
			workspaceError(c, 403, "答案来源当前不可访问")
			return
		}
		var req struct {
			Score     int    `json:"score"`
			Supported *bool  `json:"supported"`
			Comment   string `json:"comment"`
		}
		if !bindWorkspace(c, &req) {
			return
		}
		if req.Score < 1 || req.Score > 5 || req.Supported == nil || strings.TrimSpace(req.Comment) == "" || len([]rune(req.Comment)) > 2000 {
			workspaceError(c, 400, "请填写1至5分、证据结论和复核说明")
			return
		}
		review := ws.AnswerReview{ID: common.GenerateToken(), OrgID: h.org, MessageID: row.ID, ReviewerID: h.actor(c).ID, Score: req.Score, Supported: *req.Supported, Comment: req.Comment, CreatedAt: time.Now().UTC()}
		if workspaceFail(c, h.db(c).Create(&review).Error) {
			return
		}
		h.audit(c, h.actor(c), "answer.review", row.ID)
		c.JSON(201, review)
		return
	}
	if c.Query("unreviewed") == "1" {
		query = query.Where("NOT EXISTS (SELECT 1 FROM eka_workspace_answer_review r WHERE r.message_id = m.id)")
	}
	if text := c.Query("q"); text != "" {
		query = query.Where("m.question LIKE ?", "%"+text+"%")
	}
	var total int64
	var rows []ws.Message
	offset, limit := workspacePage(c, 20, 100)
	if workspaceFail(c, query.Count(&total).Error) || workspaceFail(c, query.Select("m.*").Order("m.created_at DESC,m.id DESC").Offset(offset).Limit(limit).Scan(&rows).Error) {
		return
	}
	items := []gin.H{}
	for _, row := range rows {
		var cites []ws.Citation
		var route ws.Routing
		_ = json.Unmarshal([]byte(row.Routing), &route)
		hidden := json.Unmarshal([]byte(row.Evidence), &cites) != nil || !h.evidenceAllowed(c, cites) || !h.routingContextAllowed(c, route)
		answer := row.Answer
		if hidden {
			answer = "原回答来源权限或状态已变化，当前不可查看"
			cites = nil
		}
		var validation *workspaceValidation
		if !hidden {
			_ = json.Unmarshal([]byte(row.Validation), &validation)
			if validation != nil && len(cites) == 0 {
				validation.Claims = []workspaceVerdict{}
			}
		}
		var review ws.AnswerReview
		var latest any
		if !hidden && h.db(c).Where("message_id = ? AND org_id = ?", row.ID, h.org).Order("created_at DESC,id DESC").First(&review).Error == nil {
			latest = review
		}
		items = append(items, gin.H{"id": row.ID, "question": row.Question, "answer": answer, "source_count": len(cites), "citations": cites, "created_at": row.CreatedAt, "hidden": hidden, "validation": validation, "review": latest})
	}
	c.JSON(200, gin.H{"items": items, "total": total})
}
