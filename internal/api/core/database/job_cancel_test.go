package database

import (
	"testing"
	"time"
)

func TestGetJobByID_ExistingJob_ReturnsJob(t *testing.T) {
	db := NewMockDatabase()
	j, err := NewJob("https://example.com/v1", "https://example.com/v1", JobStageQueued)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if err := db.UpsertJob(j); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}

	got, err := db.GetJobByID(j.ID)
	if err != nil {
		t.Fatalf("GetJobByID: %v", err)
	}
	if got == nil {
		t.Fatal("expected job, got nil")
	}
	if got.ID != j.ID {
		t.Errorf("expected ID %q, got %q", j.ID, got.ID)
	}
}

func TestGetJobByID_MissingJob_ReturnsNil(t *testing.T) {
	db := NewMockDatabase()

	got, err := db.GetJobByID("no-such-id")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil, got %+v", got)
	}
}

func TestDeleteJob_ExistingJob_Removed(t *testing.T) {
	db := NewMockDatabase()
	j, err := NewJob("https://example.com/v1", "https://example.com/v1", JobStageDownloading)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	j.UpdatedAt = time.Now().UTC()
	if err := db.UpsertJob(j); err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}

	if err := db.DeleteJob(j.ID); err != nil {
		t.Fatalf("DeleteJob: %v", err)
	}

	got, err := db.GetJobByID(j.ID)
	if err != nil {
		t.Fatalf("GetJobByID after delete: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil after delete, got %+v", got)
	}
}

func TestDeleteJob_MissingJob_NoError(t *testing.T) {
	db := NewMockDatabase()
	if err := db.DeleteJob("no-such-id"); err != nil {
		t.Errorf("expected no error deleting missing job, got: %v", err)
	}
}
