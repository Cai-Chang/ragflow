package workspace

import (
	"errors"
	"math"
	"time"
)

type Task struct {
	ID          string    `gorm:"primaryKey;size:32" json:"id"`
	OrgID       string    `gorm:"size:32;index:idx_ws_task_due" json:"-"`
	DocumentID  string    `gorm:"size:32;index" json:"document_id"`
	VersionID   string    `gorm:"size:32;index" json:"version_id"`
	Kind        string    `gorm:"size:24" json:"kind"`
	State       string    `gorm:"size:24;index:idx_ws_task_due" json:"state"`
	Attempts    int       `json:"attempts"`
	AvailableAt time.Time `gorm:"index:idx_ws_task_due" json:"available_at"`
	LeaseUntil  time.Time `json:"lease_until"`
	LeaseToken  string    `gorm:"size:32" json:"-"`
	Payload     string    `gorm:"type:longtext" json:"-"`
	LastError   string    `gorm:"size:500" json:"last_error"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (Task) TableName() string { return "eka_workspace_task" }

type Configuration struct {
	OrgID              string    `gorm:"primaryKey;size:32" json:"-"`
	Revision           int       `json:"revision"`
	ChatModel          string    `gorm:"size:128" json:"chat_model"`
	EmbeddingModel     string    `gorm:"size:128" json:"embedding_model"`
	RerankModel        string    `gorm:"size:128" json:"rerank_model"`
	TopK               int       `json:"top_k"`
	Similarity         float64   `json:"similarity"`
	VectorWeight       float64   `json:"vector_weight"`
	Candidates         int       `json:"candidates"`
	EmbeddingThreshold float64   `json:"embedding_threshold"`
	SetFitThreshold    float64   `json:"setfit_threshold"`
	IntentMargin       float64   `json:"intent_margin"`
	LLMThreshold       float64   `json:"llm_threshold"`
	SemanticValidation bool      `json:"semantic_validation"`
	SummaryBatchChars  int       `json:"summary_batch_chars"`
	RetentionDays      int       `json:"retention_days"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (Configuration) TableName() string { return "eka_workspace_configuration" }
func DefaultConfiguration(org string) Configuration {
	return Configuration{OrgID: org, Revision: 1, TopK: 10, Similarity: .25, VectorWeight: .3, Candidates: 64,
		EmbeddingThreshold: 1, SetFitThreshold: .75, IntentMargin: .3, LLMThreshold: .75, SemanticValidation: true, SummaryBatchChars: 6000, RetentionDays: 7}
}
func (c Configuration) Validate() error {
	if c.RetentionDays < 0 || c.RetentionDays > 365 || c.TopK < 1 || c.TopK > 50 || c.Candidates < c.TopK || c.Candidates > 200 || c.SummaryBatchChars < 1000 || c.SummaryBatchChars > 12000 {
		return errors.New("保留天数须为0至365，Top-K须为1至50，候选数须为Top-K至200，摘要批次须为1000至12000字")
	}
	for _, v := range []float64{c.Similarity, c.VectorWeight, c.EmbeddingThreshold, c.SetFitThreshold, c.IntentMargin, c.LLMThreshold} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			return errors.New("阈值和权重须在0至1之间")
		}
	}
	return nil
}

type EvaluationCase struct {
	Scenario         string    `gorm:"type:longtext" json:"-"`
	AnnotationOrigin string    `gorm:"size:40" json:"annotation_origin"`
	ID               string    `gorm:"primaryKey;size:32" json:"id"`
	OrgID            string    `gorm:"size:32;index" json:"-"`
	Name             string    `gorm:"size:120" json:"name"`
	KBID             string    `gorm:"size:32;index" json:"kb_id"`
	DocumentID       string    `gorm:"size:32" json:"document_id"`
	Query            string    `gorm:"type:text" json:"query"`
	ExpectedChunks   string    `gorm:"type:longtext" json:"-"`
	Reference        string    `gorm:"type:text" json:"reference"`
	Revision         int       `json:"revision"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (EvaluationCase) TableName() string { return "eka_workspace_evaluation_case" }

type EvaluationRun struct {
	ID            string    `gorm:"primaryKey;size:32" json:"id"`
	OrgID         string    `gorm:"size:32;index" json:"-"`
	ActorID       string    `gorm:"size:32;index" json:"actor_id"`
	State         string    `gorm:"size:24" json:"state"`
	Configuration string    `gorm:"type:longtext" json:"-"`
	Cases         string    `gorm:"type:longtext" json:"-"`
	Metrics       string    `gorm:"type:longtext" json:"-"`
	Details       string    `gorm:"type:longtext" json:"-"`
	LastError     string    `gorm:"size:500" json:"last_error"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (EvaluationRun) TableName() string { return "eka_workspace_evaluation_run" }

type AnswerReview struct {
	ID         string    `gorm:"primaryKey;size:32" json:"id"`
	OrgID      string    `gorm:"size:32;index" json:"-"`
	MessageID  string    `gorm:"size:32;index" json:"message_id"`
	ReviewerID string    `gorm:"size:32;index" json:"reviewer_id"`
	Score      int       `json:"score"`
	Supported  bool      `json:"supported"`
	Comment    string    `gorm:"type:text" json:"comment"`
	CreatedAt  time.Time `json:"created_at"`
}

func (AnswerReview) TableName() string { return "eka_workspace_answer_review" }

type AnalysisMemo struct {
	ID         string `gorm:"primaryKey;size:64"`
	OrgID      string `gorm:"size:32;index"`
	DocumentID string `gorm:"size:32;index"`
	VersionID  string `gorm:"size:32;index"`
	Payload    string `gorm:"type:longtext"`
	CreatedAt  time.Time
}

func (AnalysisMemo) TableName() string { return "eka_workspace_analysis_memo" }
func GovernanceModels() []any {
	return []any{&Task{}, &Configuration{}, &EvaluationCase{}, &EvaluationRun{}, &AnswerReview{}, &AnalysisMemo{}, &UploadIntent{}, &TaskAlert{}, &SummaryRun{}}
}
