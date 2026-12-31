package apiserver

import (
	"testing"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
)

func TestCleanupJobs_DeletesAgedDoneWithShortRetention(t *testing.T) {
	db := database.NewMockDatabase()

	seedJob := func(stage database.JobStage, age time.Duration) *database.Job {
		j, err := database.NewJob("https://example.com/p", "https://example.com/v", stage)
		if err != nil {
			t.Fatalf("NewJob: %v", err)
		}
		j.UpdatedAt = time.Now().UTC().Add(-age)
		if err := db.UpsertJob(j); err != nil {
			t.Fatalf("UpsertJob: %v", err)
		}
		return j
	}

	// 'done' jobs: old one should be cleaned by the short doneJobRetention window;
	// recent one stays.
	oldDone := seedJob(database.JobStageDone, 2*doneJobRetention)
	recentDone := seedJob(database.JobStageDone, doneJobRetention/2)

	// 'failed' jobs: old one (> failedTTL = 24h) should be cleaned;
	// recent one (< failedTTL) stays.
	failedTTL := 24 * time.Hour
	oldFailed := seedJob(database.JobStageFailed, failedTTL+time.Hour)
	recentFailed := seedJob(database.JobStageFailed, time.Hour)

	// Active job — must never be touched by cleanup regardless of age.
	activeOld := seedJob(database.JobStageDownloading, 2*failedTTL)

	cleanupJobs(db, failedTTL)

	// Check all jobs by their DB store directly (GetActiveJobs excludes done).
	ids := map[string]bool{}
	for id := range db.Jobs {
		ids[id] = true
	}

	if ids[oldDone.ID] {
		t.Errorf("old done job should have been deleted (age > doneJobRetention)")
	}
	if !ids[recentDone.ID] {
		t.Errorf("recent done job should NOT have been deleted")
	}
	if ids[oldFailed.ID] {
		t.Errorf("old failed job should have been deleted (age > failedTTL)")
	}
	if !ids[recentFailed.ID] {
		t.Errorf("recent failed job should NOT have been deleted")
	}
	if !ids[activeOld.ID] {
		t.Errorf("active job should NOT have been deleted (even though old)")
	}
}

func TestCleanupJobs_EmptyDB_NoError(t *testing.T) {
	db := database.NewMockDatabase()
	// Should not panic or error on an empty database.
	cleanupJobs(db, 24*time.Hour)
}
