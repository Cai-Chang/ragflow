package handler

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"net/url"
	"os"
	"ragflow/internal/entity"
	model "ragflow/internal/entity/models"
	"ragflow/internal/service"
	ws "ragflow/internal/workspace"
	"strconv"
	"strings"
	"time"
)

func (h *workspaceHandler) configuration(c *gin.Context) (ws.Configuration, error) {
	if value, ok := c.Get("workspace_configuration"); ok {
		return value.(ws.Configuration), nil
	}
	row := ws.Configuration{}
	err := h.db(c).Where("org_id = ?", h.org).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row = ws.DefaultConfiguration(h.org)
		err = nil
		for key, target := range map[string]*float64{"EKA_WORKSPACE_INTENT_EMBEDDING_THRESHOLD": &row.EmbeddingThreshold, "EKA_WORKSPACE_INTENT_SETFIT_THRESHOLD": &row.SetFitThreshold, "EKA_WORKSPACE_INTENT_MARGIN": &row.IntentMargin, "EKA_WORKSPACE_INTENT_LLM_THRESHOLD": &row.LLMThreshold} {
			if raw := os.Getenv(key); raw != "" {
				if value, parseErr := strconv.ParseFloat(raw, 64); parseErr == nil {
					*target = value
				}
			}
		}
	}
	if err == nil {
		err = row.Validate()
	}
	if err == nil {
		c.Set("workspace_configuration", row)
	}
	return row, err
}
func (h *workspaceHandler) chatModel(c *gin.Context) (*model.ChatModel, error) {
	cfg, err := h.configuration(c)
	if err != nil {
		return nil, err
	}
	factory := service.NewModelFactory()
	if cfg.ChatModel != "" {
		return factory.NewChatModel(h.ownerContext(c), cfg.ChatModel)
	}
	return factory.NewDefaultChatModel(h.ownerContext(c))
}

type workspaceModelChoice struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Type          int    `json:"type"`
	Provider      string `json:"provider"`
	Instance      string `json:"instance"`
	InstanceID    string `json:"instance_id"`
	BaseURL       string `json:"base_url"`
	KeyConfigured bool   `json:"key_configured"`
}

func (h *workspaceHandler) modelChoices(c *gin.Context) ([]workspaceModelChoice, error) {
	var rows []struct {
		ID, Name, Provider, Instance, InstanceID, Extra string
		Type                                            int
		KeyConfigured                                   bool
	}
	err := h.db(c).Model(&entity.TenantModel{}).Select("tenant_model.id, tenant_model.model_name AS name, tenant_model.model_type AS type, p.provider_name AS provider, i.instance_name AS instance, i.id AS instance_id, i.extra, (i.api_key <> '') AS key_configured").
		Joins("JOIN tenant_model_provider p ON p.id = tenant_model.provider_id").Joins("JOIN tenant_model_instance i ON i.id = tenant_model.instance_id").
		Where("p.tenant_id = ? AND tenant_model.status = ? AND i.status = ?", h.org, "active", "active").Order("p.provider_name,i.instance_name,tenant_model.model_name").Scan(&rows).Error
	out := []workspaceModelChoice{}
	for _, row := range rows {
		var extra map[string]any
		_ = json.Unmarshal([]byte(row.Extra), &extra)
		base, _ := extra["base_url"].(string)
		if u, e := url.Parse(base); e == nil {
			u.User = nil
			u.RawQuery = ""
			u.Fragment = ""
			base = u.String()
		} else {
			base = ""
		}
		out = append(out, workspaceModelChoice{row.ID, row.Name, row.Type, row.Provider, row.Instance, row.InstanceID, base, row.KeyConfigured})
	}
	return out, err
}
func (h *workspaceHandler) configure(c *gin.Context) {
	if c.Request.Method == "GET" {
		cfg, err := h.configuration(c)
		if workspaceFail(c, err) {
			return
		}
		models, err := h.modelChoices(c)
		if workspaceFail(c, err) {
			return
		}
		defaults := map[string]string{}
		factory := service.NewModelFactory()
		for key, kind := range map[string]entity.ModelType{"chat": entity.ModelTypeChat, "embedding": entity.ModelTypeEmbedding} {
			if info, err := factory.ResolveDefaultInfo(h.ownerContext(c), kind); err == nil {
				defaults[key] = info.Name
			}
		}
		c.JSON(200, gin.H{"configuration": cfg, "models": models, "defaults": defaults})
		return
	}
	var req ws.Configuration
	if !bindWorkspace(c, &req) {
		return
	}
	req.OrgID = h.org
	if workspaceFail(c, req.Validate()) {
		return
	}
	factory := service.NewModelFactory()
	if req.ChatModel != "" {
		if _, err := factory.NewChatModel(h.ownerContext(c), req.ChatModel); workspaceFail(c, err) {
			return
		}
	}
	if req.EmbeddingModel != "" {
		if _, err := factory.NewEmbeddingModel(h.ownerContext(c), req.EmbeddingModel); workspaceFail(c, err) {
			return
		}
	}
	if req.RerankModel != "" {
		if _, err := factory.NewRerankModel(h.ownerContext(c), req.RerankModel); workspaceFail(c, err) {
			return
		}
	}
	h.mutation.Lock()
	defer h.mutation.Unlock()
	var current ws.Configuration
	err := h.db(c).Where("org_id = ?", h.org).First(&current).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		workspaceFail(c, err)
		return
	}
	if current.OrgID != "" && req.Revision != current.Revision {
		workspaceError(c, 409, "配置已被其他管理员修改，请刷新后重试")
		return
	}
	req.Revision = current.Revision + 1
	req.UpdatedAt = time.Now().UTC()
	if current.OrgID == "" {
		if workspaceFail(c, h.db(c).Create(&req).Error) {
			return
		}
	} else {
		result := h.db(c).Model(&ws.Configuration{}).Where("org_id = ? AND revision = ?", h.org, current.Revision).Select("*").Updates(&req)
		if workspaceFail(c, result.Error) {
			return
		}
		if result.RowsAffected == 0 {
			workspaceError(c, 409, "配置版本冲突，请刷新")
			return
		}
	}
	h.audit(c, h.actor(c), "configuration.update", strconv.Itoa(req.Revision))
	c.JSON(200, req)
}

func (h *workspaceHandler) modelConnection(c *gin.Context) {
	var req struct {
		Provider  string  `json:"provider"`
		Instance  string  `json:"instance"`
		Name      string  `json:"name"`
		Type      string  `json:"type"`
		BaseURL   string  `json:"base_url"`
		APIKey    *string `json:"api_key"`
		MaxTokens int     `json:"max_tokens"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if req.Provider != "DeepSeek" && req.Provider != "OpenAI-API-Compatible" && req.Provider != "Ollama" {
		workspaceError(c, 400, "请选择支持的模型服务商")
		return
	}
	if workspaceFail(c, service.ValidateProviderInstanceName(req.Instance)) {
		return
	}
	u, err := url.Parse(req.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") || len(req.BaseURL) > 255 {
		workspaceError(c, 400, "服务地址须为不包含凭据或查询参数的HTTP(S)地址")
		return
	}
	provider := service.NewModelProviderService()
	if c.Request.Method == "PATCH" {
		var instance entity.TenantModelInstance
		err = h.db(c).Model(&entity.TenantModelInstance{}).Select("tenant_model_instance.*").Joins("JOIN tenant_model_provider p ON p.id = tenant_model_instance.provider_id").Where("tenant_model_instance.id = ? AND p.tenant_id = ? AND p.provider_name = ?", c.Param("instance"), h.org, req.Provider).First(&instance).Error
		if workspaceFail(c, err) {
			return
		}
		var models []entity.TenantModel
		if workspaceFail(c, h.db(c).Where("instance_id = ?", instance.ID).Find(&models).Error) {
			return
		}
		info := []service.CreateInstanceModelInfo{}
		for _, m := range models {
			extra := map[string]interface{}{}
			_ = json.Unmarshal([]byte(m.Extra), &extra)
			max := 8192
			if value, ok := extra["max_tokens"].(float64); ok {
				max = int(value)
			}
			info = append(info, service.CreateInstanceModelInfo{ModelName: m.ModelName, ModelTypes: entity.ModelType(m.ModelType).HumanReadable(), MaxTokens: max, Extra: extra})
		}
		var key json.RawMessage
		if req.APIKey != nil && *req.APIKey != "" {
			key, _ = json.Marshal(*req.APIKey)
		}
		_, err = provider.AlterProviderInstance(h.ownerContext(c), req.Provider, instance.ID, req.Instance, key, false, req.BaseURL, "", info)
	} else {
		if strings.TrimSpace(req.Name) == "" || len(req.Name) > 128 || req.MaxTokens < 512 || req.MaxTokens > 262144 || (req.Type != "chat" && req.Type != "embedding" && req.Type != "rerank") {
			workspaceError(c, 400, "模型名称、类型或上下文长度不正确")
			return
		}
		if _, err = provider.AddModelProvider(h.ownerContext(c), req.Provider); err == nil {
			key := ""
			if req.APIKey != nil {
				key = *req.APIKey
			}
			_, err = provider.CreateProviderInstance(h.ownerContext(c), req.Provider, req.Instance, key, req.BaseURL, "", []service.CreateInstanceModelInfo{{ModelName: req.Name, ModelTypes: []string{req.Type}, MaxTokens: req.MaxTokens}})
		}
	}
	if err != nil {
		workspaceError(c, 400, "模型连接保存失败，请检查服务商、实例名称及配置")
		return
	}
	h.audit(c, h.actor(c), "model.connection.save", req.Instance)
	c.Status(204)
}
func (h *workspaceHandler) testModel(c *gin.Context) {
	var req struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	start := time.Now()
	factory := service.NewModelFactory()
	ctx, cancel := context.WithTimeout(h.ownerContext(c), 45*time.Second)
	defer cancel()
	var err error
	dimension := 0
	switch req.Type {
	case "chat":
		var chat *model.ChatModel
		chat, err = factory.NewChatModel(ctx, req.ID)
		if err == nil {
			max := 32
			thinking := false
			var response *model.ChatResponse
			response, err = chat.ChatWithMessages(ctx, []model.Message{{Role: "user", Content: "连接测试，请仅回复OK"}}, &model.ChatConfig{MaxTokens: &max, Thinking: &thinking}, nil)
			if err == nil && (response == nil || response.Answer == nil || strings.TrimSpace(*response.Answer) == "") {
				err = errors.New("empty response")
			}
		}
	case "embedding":
		var embedding *model.EmbeddingModel
		embedding, err = factory.NewEmbeddingModel(ctx, req.ID)
		if err == nil {
			var data []model.EmbeddingData
			data, err = embedding.Embed(ctx, model.EmbedRequest{Texts: []string{"模型连接测试"}}, nil, nil)
			if err == nil && len(data) > 0 {
				dimension = len(data[0].Embedding)
			}
		}
		if err == nil && dimension == 0 {
			err = errors.New("empty embedding")
		}
	case "rerank":
		var rerank *model.RerankModel
		rerank, err = factory.NewRerankModel(ctx, req.ID)
		if err == nil {
			_, err = rerank.Rerank(ctx, model.RerankRequest{Query: "处理器", Documents: []string{"处理器规格", "差旅报销"}}, nil, nil)
		}
	default:
		workspaceError(c, 400, "模型类型不正确")
		return
	}
	if err != nil {
		workspaceError(c, 400, "连接测试失败，请检查地址、凭据、模型名称及网络")
		return
	}
	h.audit(c, h.actor(c), "model.connection.test", req.ID)
	c.JSON(200, gin.H{"passed": true, "duration_ms": time.Since(start).Milliseconds(), "dimensions": dimension})
}
