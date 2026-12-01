package handler

import (
	"encoding/json"
	"errors"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	"ragflow/internal/service/document"
	ws "ragflow/internal/workspace"
)

func (h *workspaceHandler) importOwnedDatasets() error {
	var native []entity.Knowledgebase
	if err := dao.DB.Where("tenant_id = ? AND created_by = ? AND status = ?", h.org, h.org, "1").Find(&native).Error; err != nil {
		return err
	}
	for _, kb := range native {
		var count int64
		if err := dao.DB.Model(&ws.Library{}).Where("id = ?", kb.ID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		if err := dao.DB.Transaction(func(tx *gorm.DB) error {
			lib := ws.Library{ID: kb.ID, OrgID: h.org, Name: kb.Name, Tags: "[]"}
			if kb.Description != nil {
				lib.Description = *kb.Description
			}
			if err := tx.Create(&lib).Error; err != nil {
				return err
			}
			var docs []entity.Document
			if err := tx.Where("kb_id = ? AND status = ?", kb.ID, "1").Find(&docs).Error; err != nil {
				return err
			}
			for _, d := range docs {
				name := "文档"
				if d.Name != nil {
					name = *d.Name
				}
				logical := ws.Document{ID: common.GenerateToken(), LibraryID: kb.ID, Filename: name}
				if err := tx.Create(&logical).Error; err != nil {
					return err
				}
				if err := tx.Create(&ws.Version{ID: d.ID, DocumentID: logical.ID, VersionNo: 1, Filename: name, CreatedAt: time.Now().UTC()}).Error; err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
func (h *workspaceHandler) libraries(c *gin.Context) {
	rows := []ws.Library{}
	if workspaceFail(c, h.db(c).Where("org_id = ? AND archived = ?", h.org, false).Order("name").Find(&rows).Error) {
		return
	}
	out := []gin.H{}
	u := h.actor(c)
	for _, kb := range rows {
		permission := ""
		for _, value := range []string{"manage", "upload", "read"} {
			if _, err := h.policy(c).Library(u, kb.ID, value); err == nil {
				permission = value
				break
			}
		}
		if permission != "" {
			out = append(out, gin.H{"id": kb.ID, "name": kb.Name, "description": kb.Description, "permission": permission})
		}
	}
	c.JSON(200, out)
}
func (h *workspaceHandler) createLibrary(c *gin.Context) {
	if h.actor(c).Role != "admin" {
		workspaceError(c, 403, "需要管理员权限")
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if len([]rune(req.Description)) > 2000 {
		workspaceError(c, 400, "描述过长")
		return
	}
	mode := 1
	parser := "general"
	cfg, err := h.configuration(c)
	if workspaceFail(c, err) {
		return
	}
	var embedding *string
	if cfg.EmbeddingModel != "" {
		embedding = &cfg.EmbeddingModel
	}
	created, _, err := h.dataset.datasetsService.CreateDataset(h.ownerContext(c), &service.CreateDatasetRequest{Name: req.Name, ParseType: &mode, ParserID: &parser, EmbeddingModel: embedding})
	if workspaceFail(c, err) {
		return
	}
	id, ok := created["id"].(string)
	if !ok {
		workspaceError(c, 500, "知识库创建返回值不正确")
		return
	}
	kb := ws.Library{ID: id, OrgID: h.org, Name: strings.TrimSpace(req.Name), Description: req.Description, Tags: "[]"}
	if workspaceFail(c, h.db(c).Create(&kb).Error) {
		return
	}
	h.audit(c, h.actor(c), "library.create", id)
	c.JSON(201, gin.H{"id": id, "name": kb.Name, "description": kb.Description, "permission": "manage"})
}
func (h *workspaceHandler) updateLibrary(c *gin.Context) {
	kb, err := h.policy(c).Library(h.actor(c), c.Param("kb"), "manage")
	if workspaceFail(c, err) {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" || len([]rune(req.Name)) > 100 || len([]rune(req.Description)) > 2000 {
		workspaceError(c, 400, "名称或描述长度不正确")
		return
	}
	kb.Name = strings.TrimSpace(req.Name)
	kb.Description = req.Description
	if workspaceFail(c, h.db(c).Save(&kb).Error) {
		return
	}
	h.audit(c, h.actor(c), "library.update", kb.ID)
	c.JSON(200, gin.H{"id": kb.ID, "name": kb.Name, "description": kb.Description, "permission": "manage"})
}
func (h *workspaceHandler) archiveLibrary(c *gin.Context) {
	kb, err := h.policy(c).Library(h.actor(c), c.Param("kb"), "manage")
	if workspaceFail(c, err) {
		return
	}
	if workspaceFail(c, h.db(c).Model(&kb).Update("archived", true).Error) {
		return
	}
	h.audit(c, h.actor(c), "library.archive", kb.ID)
	c.Status(204)
}
func (h *workspaceHandler) tags(c *gin.Context) {
	permission := "read"
	if c.Request.Method == "PUT" {
		permission = "manage"
	}
	kb, err := h.policy(c).Library(h.actor(c), c.Param("kb"), permission)
	if workspaceFail(c, err) {
		return
	}
	tags := []string{}
	if c.Request.Method == "PUT" {
		var req struct {
			Tags []string `json:"tags"`
		}
		if !bindWorkspace(c, &req) {
			return
		}
		if len(req.Tags) > 30 {
			workspaceError(c, 400, "标签数量过多")
			return
		}
		for _, tag := range req.Tags {
			if len([]rune(tag)) > 50 {
				workspaceError(c, 400, "标签过长")
				return
			}
		}
		tags = req.Tags
		encoded, _ := json.Marshal(tags)
		if workspaceFail(c, h.db(c).Model(&kb).Update("tags", string(encoded)).Error) {
			return
		}
		h.audit(c, h.actor(c), "library.tags", kb.ID)
	} else {
		_ = json.Unmarshal([]byte(kb.Tags), &tags)
	}
	c.JSON(200, gin.H{"tags": tags})
}
func (h *workspaceHandler) versionRows(c *gin.Context, d ws.Document) ([]ws.Version, error) {
	var rows []ws.Version
	err := h.db(c).Where("document_id = ?", d.ID).Order("version_no DESC").Find(&rows).Error
	return rows, err
}
func (h *workspaceHandler) nativeVersion(c *gin.Context, v ws.Version) (*document.DocumentResponse, error) {
	return h.doc.documentService.GetDocumentByID(h.ownerContext(c), v.ID)
}
func workspaceVersionStatus(d *document.DocumentResponse) string {
	switch d.IngestionStatus {
	case "COMPLETED":
		return "published"
	case "FAILED":
		return "failed"
	case "CANCELLED":
		return "cancelled"
	case "RUNNING":
		return "processing"
	}
	return "queued"
}
func (h *workspaceHandler) currentVersion(c *gin.Context, d ws.Document) (ws.Version, error) {
	rows, err := h.versionRows(c, d)
	if err != nil {
		return ws.Version{}, err
	}
	for _, v := range rows {
		native, err := h.nativeVersion(c, v)
		if err != nil {
			return ws.Version{}, err
		}
		if workspaceVersionStatus(native) == "published" {
			return v, nil
		}
	}
	return ws.Version{}, gorm.ErrRecordNotFound
}
func (h *workspaceHandler) documents(c *gin.Context) {
	if _, err := h.policy(c).Library(h.actor(c), c.Param("kb"), "read"); workspaceFail(c, err) {
		return
	}
	var docs []ws.Document
	if workspaceFail(c, h.db(c).Where("library_id = ? AND deleted = ?", c.Param("kb"), false).Order("filename").Find(&docs).Error) {
		return
	}
	items := []gin.H{}
	for _, d := range docs {
		if _, err := h.policy(c).Document(h.actor(c), d.ID, "read"); err != nil {
			if errors.Is(err, ws.ErrDenied) {
				continue
			}
			workspaceFail(c, err)
			return
		}
		if query := c.Query("q"); query != "" && !strings.Contains(strings.ToLower(d.Filename), strings.ToLower(query)) {
			continue
		}
		versions, err := h.versionRows(c, d)
		if workspaceFail(c, err) {
			return
		}
		if len(versions) == 0 {
			continue
		}
		latest := versions[0]
		native, err := h.nativeVersion(c, latest)
		if workspaceFail(c, err) {
			return
		}
		status := strings.ToUpper(workspaceVersionStatus(native))
		if status == "PROCESSING" {
			status = "RUNNING"
		}
		if filter := c.Query("status"); filter != "" && status != filter {
			continue
		}
		current, _ := h.currentVersion(c, d)
		items = append(items, gin.H{"id": d.ID, "filename": d.Filename, "version_no": latest.VersionNo, "current_version_id": current.ID, "latest_version_id": latest.ID, "job_id": latest.ID, "job_status": status, "stage": native.IngestionStatus, "classification": d.Classification})
	}
	offset, limit := workspacePage(c, 10, 100)
	total := len(items)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	c.JSON(200, gin.H{"items": items[offset:end], "total": total})
}
func workspacePage(c *gin.Context, defaultLimit, maxLimit int) (int, int) {
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", strconv.Itoa(defaultLimit)))
	if offset < 0 {
		offset = 0
	}
	if limit < 1 || limit > maxLimit {
		limit = defaultLimit
	}
	return offset, limit
}
func (h *workspaceHandler) versions(c *gin.Context) {
	d, err := h.policy(c).Document(h.actor(c), c.Param("doc"), "read")
	if workspaceFail(c, err) {
		return
	}
	rows, err := h.versionRows(c, d)
	if workspaceFail(c, err) {
		return
	}
	out := []gin.H{}
	for _, v := range rows {
		native, err := h.nativeVersion(c, v)
		if workspaceFail(c, err) {
			return
		}
		out = append(out, gin.H{"id": v.ID, "version_no": v.VersionNo, "status": workspaceVersionStatus(native), "job_id": v.ID, "filename": v.Filename, "chunk_count": native.ChunkNum})
	}
	c.JSON(200, out)
}
func (h *workspaceHandler) resolveVersion(c *gin.Context, permission string) (ws.Document, ws.Version, error) {
	d, err := h.policy(c).Document(h.actor(c), c.Param("doc"), permission)
	if err != nil {
		return d, ws.Version{}, err
	}
	var v ws.Version
	err = h.db(c).Where("id = ? AND document_id = ?", c.Param("version"), d.ID).First(&v).Error
	if err == nil && permission == "read" {
		native, loadErr := h.nativeVersion(c, v)
		if loadErr != nil {
			return d, v, loadErr
		}
		if workspaceVersionStatus(native) != "published" {
			if _, accessErr := h.policy(c).Document(h.actor(c), d.ID, "upload"); accessErr != nil {
				return d, v, ws.ErrDenied
			}
		}
	}
	return d, v, err
}
func (h *workspaceHandler) chunks(c *gin.Context) {
	d, v, err := h.resolveVersion(c, "read")
	if workspaceFail(c, err) {
		return
	}
	offset, limit := workspacePage(c, 30, 100)
	page := offset/limit + 1
	data, err := h.chunk.chunkService.List(h.ownerContext(c), &service.ListChunksRequest{DatasetID: d.LibraryID, DocID: v.ID, Page: &page, Size: &limit})
	if workspaceFail(c, err) {
		return
	}
	items := []ws.Citation{}
	for _, chunk := range data.Chunks {
		items = append(items, h.makeCitation(c, d, v, chunk))
	}
	c.JSON(200, gin.H{"items": items, "total": data.Total})
}
func (h *workspaceHandler) download(c *gin.Context) {
	d, v, err := h.resolveVersion(c, "read")
	if workspaceFail(c, err) {
		return
	}
	data, err := h.doc.documentService.DownloadDocument(h.ownerContext(c), d.LibraryID, v.ID)
	if workspaceFail(c, err) {
		return
	}
	h.audit(c, h.actor(c), "version.download", v.ID)
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": v.Filename}))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(200, data.ContentType, data.Data)
}
func (h *workspaceHandler) upload(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<20)
	if err := c.Request.ParseMultipartForm(8 << 20); workspaceFail(c, err) {
		return
	}
	defer c.Request.MultipartForm.RemoveAll()
	kbID := c.PostForm("kb_id")
	if _, err := h.policy(c).Library(h.actor(c), kbID, "upload"); workspaceFail(c, err) {
		return
	}
	file, err := c.FormFile("file")
	if workspaceFail(c, err) {
		return
	}
	if file.Size > 25<<20 || file.Size == 0 {
		workspaceError(c, 400, "文件须大于0且不超过25MB")
		return
	}
	suffix := strings.ToLower(filepath.Ext(file.Filename))
	if !strings.Contains("|.pdf|.docx|.xlsx|.pptx|.txt|.md|", "|"+suffix+"|") {
		workspaceError(c, 400, "文件类型不支持")
		return
	}
	if len([]rune(file.Filename)) > 255 {
		workspaceError(c, 400, "文件名过长")
		return
	}
	d := ws.Document{ID: common.GenerateToken(), LibraryID: kbID, Filename: file.Filename}
	newDocument := c.PostForm("document_id") == ""
	if !newDocument {
		d, err = h.policy(c).Document(h.actor(c), c.PostForm("document_id"), "upload")
		if workspaceFail(c, err) {
			return
		}
		if d.LibraryID != kbID {
			workspaceError(c, 403, ws.ErrDenied.Error())
			return
		}
	}
	var nativeKB entity.Knowledgebase
	if workspaceFail(c, h.db(c).Where("id = ? AND tenant_id = ?", kbID, h.org).First(&nativeKB).Error) {
		return
	}
	now := time.Now().UTC()
	intent := ws.UploadIntent{ID: common.GenerateToken(), OrgID: h.org, LibraryID: kbID, Filename: file.Filename, State: "uploading", LeaseUntil: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}
	intent.Prefix = "eka-upload-" + intent.ID
	if workspaceFail(c, h.db(c).Create(&intent).Error) {
		return
	}
	created, failures := h.doc.documentService.UploadLocalDocuments(h.ownerContext(c), &nativeKB, []*multipart.FileHeader{file}, intent.Prefix, nil)
	if len(failures) > 0 || len(created) != 1 {
		_ = h.db(c).Model(&intent).Update("state", "failed").Error
		workspaceError(c, 400, "文件存储失败，请检查服务日志")
		return
	}
	id, ok := created[0]["id"].(string)
	if !ok {
		workspaceError(c, 500, "上传返回值不正确")
		return
	}
	version := ws.Version{ID: id, DocumentID: d.ID, Filename: file.Filename, CreatedAt: time.Now().UTC()}
	err = h.db(c).Transaction(func(tx *gorm.DB) error {
		var guard ws.UploadIntent
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND state = ?", intent.ID, "uploading").First(&guard).Error; err != nil {
			return err
		}

		if newDocument {
			if err := tx.Create(&d).Error; err != nil {
				return err
			}
		} else if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND deleted = ?", d.ID, false).First(&d).Error; err != nil {
			return err
		}
		var latest ws.Version
		err := tx.Where("document_id = ?", d.ID).Order("version_no DESC").First(&latest).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		version.VersionNo = latest.VersionNo + 1
		if err := tx.Create(&version).Error; err != nil {
			return err
		}
		task := h.newTask("ingest", d, version, "")
		if err := tx.Create(&task).Error; err != nil {
			return err
		}
		return tx.Model(&guard).Updates(map[string]any{"state": "committed", "native_id": id, "updated_at": time.Now().UTC()}).Error
	})
	if err != nil {
		_ = h.db(c).Model(&intent).Update("state", "failed").Error
		_ = h.doc.documentService.DeleteDocument(h.ownerContext(c), id)
		workspaceFail(c, err)
		return
	}
	h.audit(c, h.actor(c), "version.upload", id)
	c.JSON(201, gin.H{"document_id": d.ID, "version_id": id, "version_no": version.VersionNo, "job_id": id})
}
func (h *workspaceHandler) reindex(c *gin.Context) {
	d, err := h.policy(c).Document(h.actor(c), c.Param("doc"), "upload")
	if workspaceFail(c, err) {
		return
	}
	rows, err := h.versionRows(c, d)
	if workspaceFail(c, err) {
		return
	}
	if len(rows) == 0 {
		workspaceError(c, 409, "没有可重新入库的版本")
		return
	}
	task := h.newTask("ingest", d, rows[0], "rebuild")
	if workspaceFail(c, h.db(c).Create(&task).Error) {
		return
	}
	h.audit(c, h.actor(c), "version.reindex", rows[0].ID)
	c.Status(204)
}
func (h *workspaceHandler) deleteDocument(c *gin.Context) {
	d, err := h.policy(c).Document(h.actor(c), c.Param("doc"), "manage")
	if workspaceFail(c, err) {
		return
	}
	config, err := h.configuration(c)
	if workspaceFail(c, err) {
		return
	}
	err = h.db(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND deleted = ?", d.ID, false).First(&d).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		if err := tx.Model(&d).Updates(map[string]any{"deleted": true, "purged": false, "deleted_at": now}).Error; err != nil {
			return err
		}
		var versions []ws.Version
		if err := tx.Where("document_id = ?", d.ID).Find(&versions).Error; err != nil {
			return err
		}
		for _, v := range versions {
			payload, err := h.purgeSnapshot(tx, d, v)
			if err != nil {
				return err
			}
			task := h.newTask("purge", d, v, payload)
			task.AvailableAt = now.Add(time.Duration(config.RetentionDays) * 24 * time.Hour)
			if err = tx.Create(&task).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if workspaceFail(c, err) {
		return
	}
	h.audit(c, h.actor(c), "document.remove", d.ID)
	c.Status(204)
}
func (h *workspaceHandler) documentRules(c *gin.Context) {
	d, err := h.policy(c).Document(h.actor(c), c.Param("doc"), "manage")
	if workspaceFail(c, err) {
		return
	}
	rows := []ws.Rule{}
	if workspaceFail(c, h.db(c).Where("document_id = ?", d.ID).Find(&rows).Error) {
		return
	}
	c.JSON(200, rows)
}
func (h *workspaceHandler) documentRule(c *gin.Context) {
	d, err := h.policy(c).Document(h.actor(c), c.Param("doc"), "manage")
	if workspaceFail(c, err) {
		return
	}
	var req struct {
		SubjectType string `json:"subject_type"`
		SubjectID   string `json:"subject_id"`
		UserID      string `json:"user_id"`
		Effect      string `json:"effect"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	if req.UserID != "" {
		req.SubjectType = "user"
		req.SubjectID = req.UserID
	}
	if workspaceFail(c, h.validateSubject(c, req.SubjectType, req.SubjectID)) {
		return
	}
	if req.Effect != "allow" && req.Effect != "deny" && req.Effect != "inherit" {
		workspaceError(c, 400, "规则不正确")
		return
	}
	rule := ws.Rule{DocumentID: d.ID, SubjectType: req.SubjectType, SubjectID: req.SubjectID, Effect: req.Effect}
	if req.Effect == "inherit" {
		err = h.db(c).Where("document_id = ? AND subject_type = ? AND subject_id = ?", d.ID, req.SubjectType, req.SubjectID).Delete(&ws.Rule{}).Error
	} else {
		err = h.db(c).Save(&rule).Error
	}
	if workspaceFail(c, err) {
		return
	}
	h.audit(c, h.actor(c), "document.rule", d.ID)
	c.Status(204)
}
func (h *workspaceHandler) classification(c *gin.Context) {
	d, err := h.policy(c).Document(h.actor(c), c.Param("doc"), "manage")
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
		workspaceError(c, 400, "密级须为0至5")
		return
	}
	if workspaceFail(c, h.db(c).Model(&d).Update("classification", req.Value).Error) {
		return
	}
	h.audit(c, h.actor(c), "document.classification", d.ID)
	c.Status(204)
}
func (h *workspaceHandler) job(c *gin.Context) {
	var v ws.Version
	if workspaceFail(c, h.db(c).Where("id = ?", c.Param("job")).First(&v).Error) {
		return
	}
	if _, err := h.policy(c).Document(h.actor(c), v.DocumentID, "upload"); workspaceFail(c, err) {
		return
	}
	native, err := h.nativeVersion(c, v)
	if workspaceFail(c, err) {
		return
	}
	status := strings.ToUpper(workspaceVersionStatus(native))
	if status == "PROCESSING" {
		status = "RUNNING"
	}
	c.JSON(200, gin.H{"id": v.ID, "status": status, "stage": native.IngestionStatus, "attempts": 1, "request_id": v.ID, "error_message": native.ProgressMsg})
}
func (h *workspaceHandler) makeCitation(c *gin.Context, d ws.Document, v ws.Version, chunk map[string]any) ws.Citation {
	key := textField(chunk, "chunk_id", "id")
	current, _ := h.currentVersion(c, d)
	page := 0
	for _, field := range []string{"positions", "position_int"} {
		if positions, ok := chunk[field].([]interface{}); ok && len(positions) > 0 {
			if first, ok := positions[0].([]interface{}); ok && len(first) > 0 {
				if n, ok := common.GetInt(first[0]); ok {
					page = n
				}
			}
		}
	}
	return ws.Citation{ChunkID: v.ID + "." + key, DocumentID: d.ID, VersionID: v.ID, Filename: d.Filename, VersionNo: v.VersionNo, Content: textField(chunk, "content", "content_with_weight"), PageStart: page, Historical: current.ID != v.ID}
}
func textField(data map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := data[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}
func (h *workspaceHandler) citation(c *gin.Context) {
	if strings.HasPrefix(c.Param("citation"), "migration:") {
		var rows []ws.Message
		err := h.db(c).Table("eka_workspace_message AS m").Select("m.*").Joins("JOIN eka_workspace_conversation AS v ON v.id = m.conversation_id").Where("v.user_id = ? AND m.evidence LIKE ?", h.actor(c).ID, "%"+c.Param("citation")+"%").Limit(1).Find(&rows).Error
		if workspaceFail(c, err) {
			return
		}
		for _, row := range rows {
			var cites []ws.Citation
			if json.Unmarshal([]byte(row.Evidence), &cites) != nil || !h.evidenceAllowed(c, cites) {
				break
			}
			for _, cite := range cites {
				if cite.ChunkID == c.Param("citation") {
					c.JSON(200, cite)
					return
				}
			}
		}
		workspaceError(c, 403, "历史引用不可访问")
		return
	}
	parts := strings.SplitN(c.Param("citation"), ".", 2)
	if len(parts) != 2 {
		workspaceError(c, 400, "引用ID不正确")
		return
	}
	var v ws.Version
	if workspaceFail(c, h.db(c).Where("id = ?", parts[0]).First(&v).Error) {
		return
	}
	d, err := h.policy(c).Document(h.actor(c), v.DocumentID, "read")
	if workspaceFail(c, err) {
		return
	}
	chunk, err := h.chunk.chunkService.Get(h.ownerContext(c), &service.GetChunkRequest{DatasetID: d.LibraryID, DocumentID: v.ID, ChunkID: parts[1]})
	if workspaceFail(c, err) {
		return
	}
	cite := h.makeCitation(c, d, v, chunk.Chunk)
	cite.ChunkID = c.Param("citation")
	h.audit(c, h.actor(c), "citation.open", v.ID)
	c.JSON(200, cite)
}
