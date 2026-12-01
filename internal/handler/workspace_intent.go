package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	model "ragflow/internal/entity/models"
	"ragflow/internal/service"
	ws "ragflow/internal/workspace"
)

func (h *workspaceHandler) routingContextAllowed(c *gin.Context, route ws.Routing) bool {
	u, err := h.freshUser(c)
	if err != nil {
		return false
	}
	for _, id := range route.ContextVersions {
		var v ws.Version
		if h.db(c).Where("id = ?", id).First(&v).Error != nil {
			return false
		}
		if _, err = h.policy(c).Document(u, v.DocumentID, "read"); err != nil {
			return false
		}
	}
	return true
}
func (h *workspaceHandler) authorizedIntentHistory(c *gin.Context, conversation string, targets []workspaceTarget) ([]ws.IntentTurn, error) {
	var previous []ws.Message
	if err := h.db(c).Where("conversation_id = ?", conversation).Order("created_at DESC,id DESC").Limit(12).Find(&previous).Error; err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, target := range targets {
		allowed[target.Version.ID] = true
	}
	history := []ws.IntentTurn{}
	for _, row := range previous {
		query := row.Question
		var route ws.Routing
		control := ws.ConversationControl(query)
		if row.Routing != "" {
			if json.Unmarshal([]byte(row.Routing), &route) != nil || route.Validate() != nil || !h.routingContextAllowed(c, route) {
				break
			}
			query = route.Decision.Query
			control = route.Decision.Intent == "greeting" || route.Decision.Intent == "identity" || route.Decision.Intent == "handoff"
		}
		var cites []ws.Citation
		if json.Unmarshal([]byte(row.Evidence), &cites) != nil {
			break
		}
		if len(cites) == 0 {
			if control {
				continue
			}
			break
		}
		if !h.evidenceAllowed(c, cites) {
			break
		}
		versions := []string{}
		inScope := true
		for _, cite := range cites {
			if !allowed[cite.VersionID] {
				inScope = false
				break
			}
			versions = append(versions, cite.VersionID)
		}
		if !inScope {
			break
		}
		if row.Routing != "" {
			for _, id := range route.ContextVersions {
				if !allowed[id] {
					inScope = false
					break
				}
			}
			if !inScope {
				break
			}
		}
		history = append(history, ws.IntentTurn{Query: query, Answer: row.Answer, VersionIDs: versions})
		if len(history) == 3 || route.ContextMode == "independent" {
			break
		}
	}
	for i, j := 0, len(history)-1; i < j; i, j = i+1, j-1 {
		history[i], history[j] = history[j], history[i]
	}
	return history, nil
}
func (h *workspaceHandler) intentJSON(c *gin.Context, ctx context.Context, prompt string, input, output any) error {
	chat, err := service.NewModelFactory().NewDefaultChatModel(h.ownerContext(c))
	if err != nil {
		return err
	}
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	max := 1536
	temperature := 0.0
	thinking := false
	response, err := chat.ChatWithMessages(ctx, []model.Message{{Role: "system", Content: prompt}, {Role: "user", Content: string(data)}}, &model.ChatConfig{MaxTokens: &max, Temperature: &temperature, Thinking: &thinking}, nil)
	if err != nil {
		return errors.New("路由模型暂不可用")
	}
	if response.Answer == nil {
		return errors.New("路由模型未返回内容")
	}
	text := strings.TrimSpace(*response.Answer)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	return json.Unmarshal([]byte(text), output)
}
func workspaceIntentHTTP(ctx context.Context, stage, query string) (ws.IntentCandidate, error) {
	var result ws.IntentCandidate
	base := strings.TrimRight(os.Getenv("EKA_WORKSPACE_INTENT_URL"), "/")
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return result, errors.New("意图分类服务尚未配置")
	}
	if stage != "embedding" && stage != "setfit" {
		return result, errors.New("意图分类阶段不正确")
	}
	data, _ := json.Marshal(map[string]string{"query": query})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/"+stage, bytes.NewReader(data))
	if err != nil {
		return result, err
	}
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return result, errors.New("意图分类服务响应失败")
	}
	err = json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&result)
	return result, err
}
func (h *workspaceHandler) routeQuestion(c *gin.Context, req workspaceQuestion, targets []workspaceTarget) (ws.Routing, error) {
	router := ws.DefaultIntentRouter()
	for _, item := range []struct {
		key    string
		target *float64
	}{{"EKA_WORKSPACE_INTENT_EMBEDDING_THRESHOLD", &router.EmbeddingThreshold}, {"EKA_WORKSPACE_INTENT_SETFIT_THRESHOLD", &router.SetFitThreshold}, {"EKA_WORKSPACE_INTENT_MARGIN", &router.Margin}, {"EKA_WORKSPACE_INTENT_LLM_THRESHOLD", &router.LLMThreshold}} {
		if value := os.Getenv(item.key); value != "" {
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return ws.Routing{}, errors.New("意图路由阈值配置不正确")
			}
			*item.target = parsed
		}
	}
	history, err := h.authorizedIntentHistory(c, req.ConversationID, targets)
	if err != nil {
		return ws.Routing{}, err
	}
	router.Classify = workspaceIntentHTTP
	router.JSON = func(ctx context.Context, prompt string, input, output any) error {
		return h.intentJSON(c, ctx, prompt, input, output)
	}
	router.Evidence = func(ctx context.Context, query string) ([]ws.Citation, error) { return h.retrieve(c, query, targets) }
	return router.Route(h.ownerContext(c), ws.IntentInput{Query: req.Query, History: history, HasSelection: req.KBID != "" || req.DocumentID != "", CompareSelected: len(req.VersionIDs) == 2})
}
