package workspace

import "time"

// UploadIntent is written before the first object-store operation. Only its
// exclusive prefix belongs to the orphan collector; native uploads are untouched.
type UploadIntent struct {
	ID         string    `gorm:"primaryKey;size:32" json:"id"`
	OrgID      string    `gorm:"size:32;index" json:"-"`
	LibraryID  string    `gorm:"size:32;index" json:"library_id"`
	Prefix     string    `gorm:"size:80;uniqueIndex:idx_ws_upload_prefix" json:"prefix"`
	NativeID   string    `gorm:"size:32" json:"native_id"`
	Filename   string    `gorm:"size:255" json:"filename"`
	State      string    `gorm:"size:24;index" json:"state"`
	LeaseUntil time.Time `gorm:"index" json:"lease_until"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (UploadIntent) TableName() string { return "eka_workspace_upload_intent" }

type TaskAlert struct {
	ID           string    `gorm:"primaryKey;size:64" json:"id"`
	OrgID        string    `gorm:"size:32;index" json:"-"`
	TaskID       string    `gorm:"size:32;index" json:"task_id"`
	Reason       string    `gorm:"size:32" json:"reason"`
	Severity     string    `gorm:"size:16" json:"severity"`
	State        string    `gorm:"size:16;index" json:"state"`
	Acknowledged bool      `json:"acknowledged"`
	StartedAt    time.Time `json:"started_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (TaskAlert) TableName() string { return "eka_workspace_task_alert" }

type SummaryRun struct {
	TaskID         string    `gorm:"size:32" json:"task_id"`
	ID             string    `gorm:"primaryKey;size:32" json:"id"`
	OrgID          string    `gorm:"size:32;index" json:"-"`
	UserID         string    `gorm:"size:32;index" json:"-"`
	ConversationID string    `gorm:"size:32;index" json:"conversation_id"`
	Question       string    `gorm:"type:text" json:"question"`
	Request        string    `gorm:"type:longtext" json:"-"`
	Targets        string    `gorm:"type:longtext" json:"-"`
	Routing        string    `gorm:"type:longtext" json:"-"`
	Configuration  string    `gorm:"type:longtext" json:"-"`
	State          string    `gorm:"size:24;index" json:"state"`
	Progress       string    `gorm:"size:255" json:"progress"`
	MessageID      string    `gorm:"size:32" json:"message_id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (SummaryRun) TableName() string { return "eka_workspace_summary_run" }

func TaskFailureReason(task Task, now time.Time) string {
	switch {
	case task.State == "dead":
		return "retry_exhausted"
	case task.State == "retry" && task.Attempts >= 3:
		return "repeated_failure"
	case task.State == "running" && task.LeaseUntil.Before(now.Add(-time.Minute)):
		return "lease_expired"
	case (task.State == "pending" || task.State == "waiting") && task.AvailableAt.Before(now.Add(-5*time.Minute)):
		return "queue_stalled"
	}
	return ""
}
