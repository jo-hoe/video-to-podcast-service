package database

import (
	"testing"
	"time"
)

// --- NewJob ---

func TestNewJob_ProducesValidUUID(t *testing.T) {
	j, err := NewJob("https://example.com/p", "https://example.com/v", JobStageQueued)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if j.ID == "" {
		t.Error("expected non-empty job ID")
	}
	// UUID v4 format: 8-4-4-4-12 hex chars separated by dashes (36 chars total).
	if len(j.ID) != 36 {
		t.Errorf("expected UUID length 36, got %d (%q)", len(j.ID), j.ID)
	}
}

func TestNewJob_DistinctIDs(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		j, err := NewJob("https://example.com/p", "https://example.com/v", JobStageQueued)
		if err != nil {
			t.Fatalf("NewJob: %v", err)
		}
		if seen[j.ID] {
			t.Errorf("duplicate job ID after %d iterations: %s", len(seen), j.ID)
			return
		}
		seen[j.ID] = true
	}
}

func TestNewJob_FieldsPopulated(t *testing.T) {
	parentURL := "https://example.com/playlist"
	videoURL := "https://example.com/video"
	j, err := NewJob(parentURL, videoURL, JobStageChecking)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if j.ParentURL != parentURL {
		t.Errorf("ParentURL = %q, want %q", j.ParentURL, parentURL)
	}
	if j.VideoURL != videoURL {
		t.Errorf("VideoURL = %q, want %q", j.VideoURL, videoURL)
	}
	if j.Stage != JobStageChecking {
		t.Errorf("Stage = %q, want %q", j.Stage, JobStageChecking)
	}
	if j.CreatedAt.IsZero() {
		t.Error("CreatedAt should not be zero")
	}
}

// --- MockDatabase job methods ---

func TestMockDatabase_UpsertAndGetActiveJobs(t *testing.T) {
	db := NewMockDatabase()
	j, _ := NewJob("https://example.com/p", "https://example.com/v", JobStageDownloading)
	if err := db.UpsertJob(j); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}

	jobs, err := db.GetActiveJobs(time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("expected 1 job, got %d", len(jobs))
	}
	if jobs[0].Stage != JobStageDownloading {
		t.Errorf("expected downloading, got %q", jobs[0].Stage)
	}
}

func TestMockDatabase_GetActiveJobs_ExcludesAgedTerminal(t *testing.T) {
	db := NewMockDatabase()

	// Old done job — done is always excluded from GetActiveJobs.
	old, _ := NewJob("https://old.example.com", "https://old.example.com", JobStageDone)
	old.UpdatedAt = time.Now().UTC().Add(-2 * time.Hour)
	_ = db.UpsertJob(old)

	// Recent done job — also excluded (done is NEVER shown regardless of age).
	recent, _ := NewJob("https://recent.example.com", "https://recent.example.com", JobStageDone)
	recent.UpdatedAt = time.Now().UTC()
	_ = db.UpsertJob(recent)

	// Recent failed job — inside retention window, should be included.
	recentFailed, _ := NewJob("https://failed.example.com", "https://failed.example.com", JobStageFailed)
	recentFailed.UpdatedAt = time.Now().UTC()
	_ = db.UpsertJob(recentFailed)

	// Active job — always included regardless of age.
	active, _ := NewJob("https://active.example.com", "https://active.example.com", JobStageProcessing)
	active.UpdatedAt = time.Now().UTC().Add(-2 * time.Hour) // old but non-terminal
	_ = db.UpsertJob(active)

	jobs, err := db.GetActiveJobs(30 * time.Minute)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	// Should see active + recentFailed only. Done is always excluded.
	if len(jobs) != 2 {
		t.Errorf("expected 2 jobs (active + recent failed), got %d", len(jobs))
	}
	for _, j := range jobs {
		if j.Stage == JobStageDone {
			t.Errorf("done job %s should NEVER appear in GetActiveJobs", j.ID)
		}
	}
}

func TestMockDatabase_FailInterruptedJobs(t *testing.T) {
	db := NewMockDatabase()
	stages := []JobStage{JobStageQueued, JobStageChecking, JobStageDownloading, JobStageProcessing, JobStageDone}
	for i, s := range stages {
		j, _ := NewJob("https://example.com/p", "https://example.com/v"+string(rune('0'+i)), s)
		_ = db.UpsertJob(j)
	}

	n, err := db.FailInterruptedJobs()
	if err != nil {
		t.Fatalf("FailInterruptedJobs: %v", err)
	}
	// 4 active stages should be flipped; 1 terminal (done) stays.
	if n != 4 {
		t.Errorf("expected 4 interrupted jobs, got %d", n)
	}
	for _, j := range db.Jobs {
		if j.Stage == JobStageQueued || j.Stage == JobStageChecking ||
			j.Stage == JobStageDownloading || j.Stage == JobStageProcessing {
			t.Errorf("job %s still in active stage %q after FailInterruptedJobs", j.ID, j.Stage)
		}
	}
}

func TestMockDatabase_DeleteTerminalJobsBefore(t *testing.T) {
	db := NewMockDatabase()

	old := time.Now().UTC().Add(-2 * time.Hour)
	recent := time.Now().UTC()
	cutoff := time.Now().UTC().Add(-30 * time.Minute)

	// Old terminal — should be deleted.
	j1, _ := NewJob("https://example.com/old-done", "https://example.com/old-done", JobStageDone)
	j1.UpdatedAt = old
	_ = db.UpsertJob(j1)

	// Recent terminal — should stay.
	j2, _ := NewJob("https://example.com/recent-done", "https://example.com/recent-done", JobStageDone)
	j2.UpdatedAt = recent
	_ = db.UpsertJob(j2)

	// Old active — should NOT be deleted by this method.
	j3, _ := NewJob("https://example.com/active", "https://example.com/active", JobStageDownloading)
	j3.UpdatedAt = old
	_ = db.UpsertJob(j3)

	n, err := db.DeleteTerminalJobsBefore(cutoff)
	if err != nil {
		t.Fatalf("DeleteTerminalJobsBefore: %v", err)
	}
	if n != 1 {
		t.Errorf("expected 1 deleted, got %d", n)
	}
	if _, ok := db.Jobs[j1.ID]; ok {
		t.Error("old done job should have been deleted")
	}
	if _, ok := db.Jobs[j2.ID]; !ok {
		t.Error("recent done job should NOT have been deleted")
	}
	if _, ok := db.Jobs[j3.ID]; !ok {
		t.Error("active job should NOT have been deleted")
	}
}
