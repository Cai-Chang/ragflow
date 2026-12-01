package workspace

import (
	"testing"
	"time"
)

func TestOperationalAlertsRespectFutureRetentionAndResolvedJobs(t *testing.T) {
	now := time.Now().UTC()
	jobs := []Task{
		{Kind: "purge", State: "pending", AvailableAt: now.Add(7 * 24 * time.Hour)},
		{Kind: "summary", State: "running", LeaseUntil: now.Add(time.Minute)},
		{State: "succeeded", Attempts: 8},
		{State: "cancelled", Attempts: 8},
	}
	for _, job := range jobs {
		if got := TaskFailureReason(job, now); got != "" {
			t.Fatalf("healthy or intentionally deferred task alerted: %s", got)
		}
	}
	if got := TaskFailureReason(Task{State: "pending", AvailableAt: now.Add(-10 * time.Minute)}, now); got != "queue_stalled" {
		t.Fatal(got)
	}
	if got := TaskFailureReason(Task{State: "retry", Attempts: 3}, now); got != "repeated_failure" {
		t.Fatal(got)
	}
	if got := TaskFailureReason(Task{State: "dead", Attempts: 8}, now); got != "retry_exhausted" {
		t.Fatal(got)
	}
}
