package database

import (
	"fmt"
	"os"
	"testing"
	"time"
)

const (
	testDBFile   = "test_podcast_items.db"
	testItemID   = "test-id"
	testTitle    = "Test Title"
	testDesc     = "Test Description"
	testAuthor   = "Test Author"
	testThumb    = "test_thumbnail.jpg"
	testVideoURL = "http://example.com/video"
	testAudio    = "audio.mp3"
	duration     = 120000 // 2 minutes in milliseconds
)

func TestInsertReplacePodcastItem(t *testing.T) {
	db := setupTestDB(t)
	defer cleanupTestDB(t, db)
	item := getDemoPodcastItem()
	err := db.InsertReplacePodcastItem(item)
	if err != nil {
		t.Fatalf("failed to create podcast item: %v", err)
	}
	fetched, err := getPodcastItemByID(t, db, item.ID)
	if err != nil {
		t.Fatalf("failed to fetch podcast item: %v", err)
	}
	if fetched == nil {
		t.Fatal("podcast item not found after creation")
	}
	if fetched.Title != item.Title {
		t.Errorf("expected title %q, got %q", item.Title, fetched.Title)
	}
}

func TestCreatePodcastItemTwice(t *testing.T) {
	db := setupTestDB(t)
	defer cleanupTestDB(t, db)
	item := getDemoPodcastItem()
	updated := &PodcastItem{
		ID:                     item.ID,
		Title:                  item.Title,
		Description:            item.Description,
		Author:                 item.Author,
		Thumbnail:              item.Thumbnail,
		DurationInMilliseconds: 150000, // Updated duration
		VideoURL:               item.VideoURL,
		AudioFilePath:          item.AudioFilePath,
		CreatedAt:              item.CreatedAt,
		UpdatedAt:              time.Now(), // Updated time
	}

	err := db.InsertReplacePodcastItem(item)
	if err != nil {
		t.Fatalf("failed to create podcast item: %v", err)
	}
	err = db.InsertReplacePodcastItem(updated)
	if err != nil {
		t.Fatalf("failed to update podcast item: %v", err)
	}

	foundItem, err := getPodcastItemByID(t, db, item.ID)

	if err != nil {
		t.Fatalf("failed to fetch podcast item: %v", err)
	}
	if foundItem == nil {
		t.Fatal("podcast item not found after update")
	}
	if foundItem.DurationInMilliseconds != updated.DurationInMilliseconds {
		t.Errorf("expected duration %d, got %d", updated.DurationInMilliseconds, foundItem.DurationInMilliseconds)
	}
}

func getPodcastItemByID(_ *testing.T, db *SQLiteDatabase, id string) (*PodcastItem, error) {
	allItems, err := db.GetAllPodcastItems()
	if err != nil {
		return nil, err
	}
	foundItem := &PodcastItem{}
	for _, fetched := range allItems {
		if fetched.ID == id {
			foundItem = fetched
			break
		}
	}
	if foundItem.ID == "" {
		return nil, fmt.Errorf("podcast item with ID %s not found", id)
	}
	return foundItem, nil
}

func getDemoPodcastItem() *PodcastItem {
	return &PodcastItem{
		ID:                     testItemID,
		Title:                  testTitle,
		Description:            testDesc,
		Author:                 testAuthor,
		Thumbnail:              testThumb,
		DurationInMilliseconds: duration,
		VideoURL:               testVideoURL,
		AudioFilePath:          testAudio,
		CreatedAt:              time.Now(),
		UpdatedAt:              time.Now(),
	}
}

func setupTestDB(t *testing.T) *SQLiteDatabase {
	db := NewSQLiteDatabase(testDBFile)
	_, err := db.CreateDatabase()
	if err != nil {
		t.Fatalf("failed to create database: %v", err)
	}
	return db
}

func cleanupTestDB(t *testing.T, db *SQLiteDatabase) {
	err := db.DropDatabase()
	if err != nil {
		t.Fatalf("failed to drop database: %v", err)
	}
}

// --- Job tests ---

func setupJobTestDB(t *testing.T) *SQLiteDatabase {
	t.Helper()
	db := NewSQLiteDatabase("test_jobs.db")
	if _, err := db.CreateDatabase(); err != nil {
		t.Fatalf("failed to create job test database: %v", err)
	}
	return db
}

func TestUpsertJob_AndGetActiveJobs(t *testing.T) {
	db := setupJobTestDB(t)
	defer func() { _ = db.DropDatabase() }()

	job, err := NewJob("https://example.com/v1", "https://example.com/v1", JobStageDownloading)
	if err != nil {
		t.Fatalf("failed to create job: %v", err)
	}
	if err := db.UpsertJob(job); err != nil {
		t.Fatalf("failed to upsert job: %v", err)
	}

	jobs, err := db.GetActiveJobs(10 * time.Minute)
	if err != nil {
		t.Fatalf("failed to get active jobs: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("expected 1 job, got %d", len(jobs))
	}
	if jobs[0].Stage != JobStageDownloading {
		t.Errorf("expected stage downloading, got %s", jobs[0].Stage)
	}
}

func TestFailInterruptedJobs(t *testing.T) {
	db := setupJobTestDB(t)
	defer func() { _ = db.DropDatabase() }()

	// Insert two active jobs and one already-terminal job.
	for i, stage := range []JobStage{JobStageChecking, JobStageDownloading, JobStageDone} {
		j, err := NewJob(fmt.Sprintf("https://example.com/v%d", i), fmt.Sprintf("https://example.com/v%d", i), stage)
		if err != nil {
			t.Fatalf("failed to create job: %v", err)
		}
		if err := db.UpsertJob(j); err != nil {
			t.Fatalf("failed to upsert job: %v", err)
		}
	}

	n, err := db.FailInterruptedJobs()
	if err != nil {
		t.Fatalf("FailInterruptedJobs failed: %v", err)
	}
	if n != 2 {
		t.Errorf("expected 2 interrupted jobs marked failed, got %d", n)
	}

	jobs, err := db.GetActiveJobs(10 * time.Minute)
	if err != nil {
		t.Fatalf("failed to get active jobs: %v", err)
	}
	for _, j := range jobs {
		if j.Stage == JobStageChecking || j.Stage == JobStageDownloading {
			t.Errorf("expected no active jobs, but found stage %s", j.Stage)
		}
	}
}

func TestDeleteTerminalJobsBefore(t *testing.T) {
	db := setupJobTestDB(t)
	defer func() { _ = db.DropDatabase() }()

	old := time.Now().UTC().Add(-20 * time.Minute)
	recent := time.Now().UTC()

	// Old failed job — should be deleted (failed + old).
	j1, _ := NewJob("https://example.com/old-failed", "https://example.com/old-failed", JobStageFailed)
	j1.UpdatedAt = old
	if err := db.UpsertJob(j1); err != nil {
		t.Fatalf("failed to upsert j1: %v", err)
	}

	// Recent failed job — should be kept (within cutoff).
	j2, _ := NewJob("https://example.com/recent-failed", "https://example.com/recent-failed", JobStageFailed)
	j2.UpdatedAt = recent
	if err := db.UpsertJob(j2); err != nil {
		t.Fatalf("failed to upsert j2: %v", err)
	}

	// Active job (downloading) — should never be deleted by this method.
	j3, _ := NewJob("https://example.com/active", "https://example.com/active", JobStageDownloading)
	j3.UpdatedAt = old
	if err := db.UpsertJob(j3); err != nil {
		t.Fatalf("failed to upsert j3: %v", err)
	}

	cutoff := time.Now().UTC().Add(-10 * time.Minute)
	n, err := db.DeleteTerminalJobsBefore(cutoff)
	if err != nil {
		t.Fatalf("DeleteTerminalJobsBefore failed: %v", err)
	}
	if n != 1 {
		t.Errorf("expected 1 deleted, got %d", n)
	}

	// Use a generous retention (1h) so recent failed + active both appear.
	jobs, err := db.GetActiveJobs(time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs failed: %v", err)
	}
	// active + recent failed = 2
	if len(jobs) != 2 {
		t.Errorf("expected 2 remaining jobs (active + recent failed), got %d", len(jobs))
	}
}

// TestCloseConnection_NilsHandle verifies that CloseConnection clears the internal
// db handle so a subsequent call through ensureOpen (e.g. via InitializeDatabase)
// opens a fresh connection instead of using the closed one.
// Regression test for: CloseConnection used to close s.db without setting it to nil,
// causing ensureOpen's "if s.db != nil" guard to skip reopening and silently fail.
func TestCloseConnection_NilsHandle(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping sqlite connection test in short mode")
	}

	dbFile := t.TempDir() + "/test_close_nil.db"
	t.Cleanup(func() { _ = os.Remove(dbFile) })

	db := NewSQLiteDatabase(dbFile)
	if _, err := db.CreateDatabase(); err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	// Close the connection.
	if err := db.CloseConnection(); err != nil {
		t.Fatalf("CloseConnection: %v", err)
	}
	// Re-open via InitializeDatabase — must not return "sql: database is closed".
	if _, err := db.InitializeDatabase(); err != nil {
		t.Fatalf("InitializeDatabase after CloseConnection: %v", err)
	}
	t.Cleanup(func() { _ = db.CloseConnection() })

	// Verify the connection is usable.
	items, err := db.GetAllPodcastItems()
	if err != nil {
		t.Errorf("GetAllPodcastItems after reopen: %v — connection was not reopened after CloseConnection", err)
	}
	if items == nil {
		items = []*PodcastItem{} // nil slice is fine, just checking no error
	}
	_ = items
}
// opening a pre-existing database (one that only has the podcast_items table) must
// automatically create the download_jobs table so job CRUD works without manual migration.
//
// This is an integration test: it creates a real SQLite file, manually drops the
// download_jobs table to simulate a pre-upgrade database, then reopens it and asserts
// the table is recreated by ensureOpen/migrate.
func TestMigrateCreatesJobsTableOnExistingDB(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping migration integration test in short mode")
	}

	dbFile := t.TempDir() + "/test_migrate_existing.db"
	t.Cleanup(func() { _ = os.Remove(dbFile) })

	// Create the database — both tables are created by migrate.
	db := NewSQLiteDatabase(dbFile)
	if _, err := db.CreateDatabase(); err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	// Manually drop the download_jobs table to simulate a pre-existing database
	// that was created before the jobs feature was added.
	if _, err := db.db.Exec("DROP TABLE IF EXISTS " + jobsTableName); err != nil {
		t.Fatalf("DROP TABLE: %v", err)
	}
	// Close the connection (clears the handle) so the next open goes through
	// ensureOpen/migrate fresh.
	if err := db.CloseConnection(); err != nil {
		t.Fatalf("CloseConnection: %v", err)
	}

	// Reopen via InitializeDatabase — this calls ensureOpen which runs migrate.
	if _, err := db.InitializeDatabase(); err != nil {
		t.Fatalf("InitializeDatabase: %v", err)
	}
	// Ensure the connection is closed cleanly at the end of the test.
	t.Cleanup(func() { _ = db.CloseConnection() })

	// If migrate ran correctly, job CRUD should now work without error.
	j, err := NewJob("https://example.com/p", "https://example.com/v", JobStageQueued)
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if err := db.UpsertJob(j); err != nil {
		t.Fatalf("UpsertJob after re-open: %v — download_jobs table was not recreated by migrate", err)
	}
	jobs, err := db.GetActiveJobs(time.Hour)
	if err != nil {
		t.Fatalf("GetActiveJobs: %v", err)
	}
	if len(jobs) != 1 {
		t.Errorf("expected 1 job after migration, got %d", len(jobs))
	}
}
