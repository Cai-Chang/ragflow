package workspace

import (
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"testing"
	"time"
)

func TestTaskLeaseRecoveryAndTenantIsolation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&Task{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	now := time.Now().UTC()
	task := Task{ID: "job", OrgID: "org", Kind: "ingest", State: "pending", AvailableAt: now.Add(-time.Second), LeaseUntil: now, CreatedAt: now, UpdatedAt: now}
	if err = db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ClaimTask(db, "other", "x", now); err != nil || ok {
		t.Fatalf("foreign claim: %v %v", ok, err)
	}
	first, ok, err := ClaimTask(db, "org", "worker-a", now)
	if err != nil || !ok || first.LeaseToken != "worker-a" {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	if _, ok, err := ClaimTask(db, "org", "worker-b", now); err != nil || ok {
		t.Fatal("active lease stolen")
	}
	recovered, ok, err := ClaimTask(db, "org", "worker-b", now.Add(3*time.Minute))
	if err != nil || !ok || recovered.LeaseToken != "worker-b" {
		t.Fatal("expired lease not recovered")
	}
	result := db.Model(&Task{}).Where("id = ? AND lease_token = ?", task.ID, "worker-a").Update("state", "succeeded")
	if result.Error != nil || result.RowsAffected != 0 {
		t.Fatal("stale worker settled recovered task")
	}
}

func TestConfigurationBoundsAndFalseValues(t *testing.T) {
	cfg := DefaultConfiguration("org")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.Similarity = 0
	cfg.VectorWeight = 0
	cfg.SemanticValidation = false
	cfg.RetentionDays = 0
	if err := cfg.Validate(); err != nil {
		t.Fatal("valid zero values rejected", err)
	}
	cfg.Candidates = cfg.TopK - 1
	if err := cfg.Validate(); err == nil {
		t.Fatal("insufficient candidates accepted")
	}
	cfg = DefaultConfiguration("org")
	cfg.RetentionDays = -1
	if err := cfg.Validate(); err == nil {
		t.Fatal("negative retention accepted")
	}
}
