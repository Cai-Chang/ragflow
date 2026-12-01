// Package workspace owns the enterprise workbench's accounts, authorization and document versions.
package workspace

import "time"

type User struct {
	ID           string `gorm:"primaryKey;size:32" json:"id"`
	OrgID        string `gorm:"size:32;uniqueIndex:idx_ws_username" json:"-"`
	Username     string `gorm:"size:100;uniqueIndex:idx_ws_username" json:"username"`
	Password     string `gorm:"size:255" json:"-"`
	Role         string `gorm:"size:16" json:"role"`
	DepartmentID string `gorm:"size:32" json:"department_id"`
	Clearance    int    `json:"clearance"`
	Active       bool   `json:"active"`
}

func (User) TableName() string { return "eka_workspace_user" }

type Session struct {
	Hash      string `gorm:"primaryKey;size:64"`
	UserID    string `gorm:"size:32;index"`
	ExpiresAt time.Time
}

type OIDCIdentity struct {
	ID      string `gorm:"primaryKey;size:32" json:"id"`
	OrgID   string `gorm:"size:32;uniqueIndex:idx_ws_oidc" json:"-"`
	Issuer  string `gorm:"size:255;uniqueIndex:idx_ws_oidc" json:"issuer"`
	Subject string `gorm:"size:255;uniqueIndex:idx_ws_oidc" json:"subject"`
	UserID  string `gorm:"size:32;index" json:"user_id"`
}

func (OIDCIdentity) TableName() string { return "eka_workspace_oidc_identity" }

func (Session) TableName() string { return "eka_workspace_session" }

type Department struct {
	ID       string `gorm:"primaryKey;size:32" json:"id"`
	OrgID    string `gorm:"size:32;index" json:"-"`
	Name     string `gorm:"size:100" json:"name"`
	ParentID string `gorm:"size:32" json:"parent_id"`
}

func (Department) TableName() string { return "eka_workspace_department" }

type Role struct {
	ID    string `gorm:"primaryKey;size:32" json:"id"`
	OrgID string `gorm:"size:32;index" json:"-"`
	Name  string `gorm:"size:100" json:"name"`
}

func (Role) TableName() string { return "eka_workspace_role" }

type UserRole struct {
	UserID string `gorm:"primaryKey;size:32" json:"user_id"`
	RoleID string `gorm:"primaryKey;size:32" json:"role_id"`
}

func (UserRole) TableName() string { return "eka_workspace_user_role" }

type Library struct {
	ID          string `gorm:"primaryKey;size:32" json:"id"`
	OrgID       string `gorm:"size:32;index" json:"-"`
	Name        string `gorm:"size:100" json:"name"`
	Description string `gorm:"type:text" json:"description"`
	Tags        string `gorm:"type:text" json:"-"`
	Archived    bool   `json:"archived"`
}

func (Library) TableName() string { return "eka_workspace_library" }

type Grant struct {
	LibraryID   string `gorm:"primaryKey;size:32" json:"kb_id"`
	SubjectType string `gorm:"primaryKey;size:16" json:"subject_type"`
	SubjectID   string `gorm:"primaryKey;size:32" json:"subject_id"`
	Permission  string `gorm:"size:16" json:"permission"`
}

func (Grant) TableName() string { return "eka_workspace_grant" }

type Document struct {
	ID             string     `gorm:"primaryKey;size:32" json:"id"`
	LibraryID      string     `gorm:"size:32;index" json:"kb_id"`
	Filename       string     `gorm:"size:255" json:"filename"`
	Classification int        `json:"classification"`
	Deleted        bool       `json:"-"`
	PurgeStarted   bool       `json:"purge_started"`
	Purged         bool       `json:"purged"`
	DeletedAt      *time.Time `json:"deleted_at,omitempty"`
}

func (Document) TableName() string { return "eka_workspace_document" }

// Each version points at a separate immutable RAGFlow document and object.
type Version struct {
	ID         string    `gorm:"primaryKey;size:32" json:"id"`
	DocumentID string    `gorm:"size:32;uniqueIndex:idx_ws_version" json:"document_id"`
	VersionNo  int       `gorm:"uniqueIndex:idx_ws_version" json:"version_no"`
	Filename   string    `gorm:"size:255" json:"filename"`
	CreatedAt  time.Time `json:"created_at"`
}

func (Version) TableName() string { return "eka_workspace_version" }

type Rule struct {
	DocumentID  string `gorm:"primaryKey;size:32" json:"document_id"`
	SubjectType string `gorm:"primaryKey;size:16" json:"subject_type"`
	SubjectID   string `gorm:"primaryKey;size:32" json:"subject_id"`
	Effect      string `gorm:"size:16" json:"effect"`
}

func (Rule) TableName() string { return "eka_workspace_rule" }

type Conversation struct {
	Kind      string    `gorm:"size:24;default:chat" json:"kind"`
	ID        string    `gorm:"primaryKey;size:32" json:"id"`
	UserID    string    `gorm:"size:32;index" json:"-"`
	Title     string    `gorm:"size:120" json:"title"`
	CreatedAt time.Time `json:"created_at"`
}

func (Conversation) TableName() string { return "eka_workspace_conversation" }

type Citation struct {
	ChunkID    string `json:"chunk_id"`
	DocumentID string `json:"document_id"`
	VersionID  string `json:"version_id"`
	Filename   string `json:"filename"`
	VersionNo  int    `json:"version_no"`
	PageStart  int    `json:"page_start,omitempty"`
	Content    string `json:"content"`
	Historical bool   `json:"historical"`
}

type Message struct {
	ID             string    `gorm:"primaryKey;size:32" json:"id"`
	ConversationID string    `gorm:"size:32;index" json:"-"`
	Question       string    `gorm:"type:text" json:"question"`
	Answer         string    `gorm:"type:longtext" json:"answer"`
	Evidence       string    `gorm:"type:longtext" json:"-"`
	Routing        string    `gorm:"type:longtext" json:"-"`
	Analysis       string    `gorm:"type:longtext" json:"-"`
	Validation     string    `gorm:"type:longtext" json:"-"`
	CreatedAt      time.Time `json:"created_at"`
}

func (Message) TableName() string { return "eka_workspace_message" }

type IntentReview struct {
	MessageID  string    `gorm:"primaryKey;size:32" json:"message_id"`
	ReviewerID string    `gorm:"size:32" json:"reviewer_id"`
	Intent     string    `gorm:"size:32" json:"intent"`
	ReviewedAt time.Time `json:"reviewed_at"`
}

func (IntentReview) TableName() string { return "eka_workspace_intent_review" }

type Audit struct {
	ID         string    `gorm:"primaryKey;size:32" json:"id"`
	OrgID      string    `gorm:"size:32;index" json:"-"`
	ActorID    string    `gorm:"size:32" json:"actor_id"`
	Username   string    `gorm:"size:100" json:"username"`
	Action     string    `gorm:"size:100" json:"action"`
	ResourceID string    `gorm:"size:64" json:"resource_id"`
	CreatedAt  time.Time `json:"created_at"`
}

func (Audit) TableName() string { return "eka_workspace_audit" }

type Feedback struct {
	MessageID string `gorm:"primaryKey;size:32" json:"message_id"`
	UserID    string `gorm:"size:32" json:"-"`
	Helpful   bool   `json:"helpful"`
	Reason    string `gorm:"size:500" json:"reason"`
}

func (Feedback) TableName() string { return "eka_workspace_feedback" }

func Models() []any {
	return append([]any{&User{}, &Session{}, &Department{}, &Role{}, &UserRole{}, &Library{}, &Grant{}, &Document{}, &Version{}, &Rule{}, &Conversation{}, &Message{}, &Audit{}, &Feedback{}, &IntentReview{}, &OIDCIdentity{}}, GovernanceModels()...)
}
