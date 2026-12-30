package apiserver

import (
	"testing"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
)

func TestCleanupTerminalJobs_DeletesOnlyAgedTerminalRows(t *testing.T) {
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

	// Old terminal jobs (> retention) — should be deleted.
	oldDone := seedJob(database.JobStageDone, 2*jobCleanupRetention)
	oldFailed := seedJob(database.JobStageFailed, 2*jobCleanupRetention)
	oldSkipped := seedJob(database.JobStageSkipped, 2*jobCleanupRetention)

	// Recent terminal job (< retention) — should stay.
	recentDone := seedJob(database.JobStageDone, jobCleanupRetention/2)

	// Active job (old) — must never be deleted by cleanupTerminalJobs.
	activeOld := seedJob(database.JobStageDownloading, 2*jobCleanupRetention)

	cleanupTerminalJobs(db)

	remaining, err := db.GetActiveJobs(24 * time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}

	ids := map[string]bool{}
	for _, j := range remaining {
		ids[j.ID] = true
	}

	for _, deleted := range []*database.Job{oldDone, oldFailed, oldSkipped} {
		if ids[deleted.ID] {
			t.Errorf("job %s (stage=%s, old) should have been deleted", deleted.ID, deleted.Stage)
		}
	}
	if !ids[recentDone.ID] {
		t.Errorf("recent done job %s should NOT have been deleted", recentDone.ID)
	}
	if !ids[activeOld.ID] {
		t.Errorf("active job %s should NOT have been deleted (even though old)", activeOld.ID)
	}
}

func TestCleanupTerminalJobs_EmptyDB_NoError(t *testing.T) {
	db := database.NewMockDatabase()
	// Should not panic or error on an empty database.
	cleanupTerminalJobs(db)
}
