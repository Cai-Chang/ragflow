package workspace

import (
	"gorm.io/gorm"
	"time"
)

// ClaimTask uses a compare-and-swap lease. Multiple API instances can poll the
// same outbox; only the successful claimant may settle or retry the task.
func ClaimTask(db *gorm.DB, org, token string, now time.Time) (Task, bool, error) {
	var task Task
	err := db.Where("org_id = ? AND available_at <= ? AND (state IN ? OR (state = ? AND lease_until < ?))", org, now, []string{"pending", "retry", "waiting"}, "running", now).Order("available_at,id").First(&task).Error
	if err == gorm.ErrRecordNotFound {
		return task, false, nil
	}
	if err != nil {
		return task, false, err
	}
	result := db.Model(&Task{}).Where("id = ? AND (state IN ? OR (state = ? AND lease_until < ?))", task.ID, []string{"pending", "retry", "waiting"}, "running", now).
		Updates(map[string]any{"state": "running", "lease_token": token, "lease_until": now.Add(2 * time.Minute), "updated_at": now})
	if result.Error != nil {
		return task, false, result.Error
	}
	if result.RowsAffected == 0 {
		return task, false, nil
	}
	task.State = "running"
	task.LeaseToken = token
	return task, true, nil
}
func RetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 8 {
		attempt = 8
	}
	return time.Duration(1<<attempt) * time.Second
}
