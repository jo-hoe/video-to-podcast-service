// Package database provides podcast item persistence and database factory helpers.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"

	// imported for side effect: registers the sqlite3 driver
	_ "github.com/mattn/go-sqlite3"
)

const (
	defaultDatabaseName     = "podcast_items"
	defaultDatabaseExt      = ".db"
	defaultDatabaseFileName = defaultDatabaseName + defaultDatabaseExt
	jobsTableName           = "download_jobs"
)

// SQLiteDatabase implements the Database interface using SQLite and prepared statements.
type SQLiteDatabase struct {
	db               *sql.DB
	connectionString string
}

// NewSQLiteDatabase returns a SQLiteDatabase backed by the given connection string.
func NewSQLiteDatabase(connectionString string) *SQLiteDatabase {
	return &SQLiteDatabase{
		connectionString: connectionString,
	}
}

// InitializeDatabase opens the connection if needed and returns the underlying *sql.DB.
func (s *SQLiteDatabase) InitializeDatabase() (*sql.DB, error) {
	if err := s.ensureOpen(); err != nil {
		return nil, err
	}
	return s.db, nil
}

// CreateDatabase ensures the connection is open and all tables exist. Safe to call on
// both new and existing databases — all DDL is CREATE TABLE IF NOT EXISTS.
func (s *SQLiteDatabase) CreateDatabase() (*sql.DB, error) {
	// Handle empty connection string by setting a default file-based database
	if s.connectionString == "" {
		s.connectionString = defaultDatabaseFileName
	}
	if err := s.ensureOpen(); err != nil {
		return nil, err
	}
	return s.db, nil
}

// ensureOpen opens (and pings) the database connection if it is not already open,
// then runs idempotent migrations so all tables exist on both new and existing DBs.
func (s *SQLiteDatabase) ensureOpen() error {
	if s.db != nil {
		return nil
	}
	db, err := sql.Open("sqlite3", s.connectionString)
	if err != nil {
		return fmt.Errorf("opening database: %w", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		return fmt.Errorf("pinging database: %w", err)
	}
	s.db = db
	return s.migrate()
}

// migrate runs CREATE TABLE IF NOT EXISTS for every table so it is safe to call on
// both brand-new and pre-existing databases.
func (s *SQLiteDatabase) migrate() error {
	stmts := []string{
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id TEXT PRIMARY KEY,
			title TEXT,
			description TEXT,
			author TEXT,
			thumbnail TEXT,
			duration_in_milliseconds INTEGER,
			video_url TEXT,
			audio_file_path TEXT,
			created_at DATETIME,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`, defaultDatabaseName),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id TEXT PRIMARY KEY,
			parent_url TEXT,
			video_url TEXT,
			title TEXT,
			stage TEXT,
			error_message TEXT,
			created_at DATETIME,
			updated_at DATETIME
		)`, jobsTableName),
	}
	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(context.Background(), stmt); err != nil {
			return fmt.Errorf("migration: %w", err)
		}
	}
	return nil
}

// DoesDatabaseExist reports whether the podcast items table exists in the database.
func (s *SQLiteDatabase) DoesDatabaseExist() bool {
	// Ensure the connection is open before inspecting the schema; on a cold
	// start s.db is nil, so without this the check would always report false.
	if err := s.ensureOpen(); err != nil {
		return false
	}
	var exists bool
	// Check if the table exists in the database
	err := s.db.QueryRowContext(context.Background(), fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='%s')`, defaultDatabaseName)).Scan(&exists)
	if err != nil {
		return false
	}
	return exists
}

// InsertReplacePodcastItem inserts the item, replacing any existing row with the same id.
func (s *SQLiteDatabase) InsertReplacePodcastItem(item *PodcastItem) error {
	stmt, err := s.db.PrepareContext(context.Background(), fmt.Sprintf(`INSERT OR REPLACE INTO %s (
		id, title, description, author, thumbnail, duration_in_milliseconds, video_url, audio_file_path, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, defaultDatabaseName))
	if err != nil {
		return fmt.Errorf("preparing insert statement: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	_, err = stmt.ExecContext(context.Background(),
		item.ID, item.Title, item.Description, item.Author, item.Thumbnail,
		item.DurationInMilliseconds, item.VideoURL, item.AudioFilePath, item.CreatedAt.UTC(), item.UpdatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("executing insert statement: %w", err)
	}
	return nil
}

// GetAllPodcastItems returns all podcast items stored in the database.
func (s *SQLiteDatabase) GetAllPodcastItems() ([]*PodcastItem, error) {
	rows, err := s.db.QueryContext(context.Background(), fmt.Sprintf(`SELECT id, title, description, author, thumbnail, duration_in_milliseconds, video_url, audio_file_path, created_at, updated_at FROM %s`, defaultDatabaseName))
	if err != nil {
		return nil, fmt.Errorf("querying podcast items: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var items []*PodcastItem
	for rows.Next() {
		item := &PodcastItem{}
		err := rows.Scan(&item.ID, &item.Title, &item.Description, &item.Author, &item.Thumbnail, &item.DurationInMilliseconds, &item.VideoURL, &item.AudioFilePath, &item.CreatedAt, &item.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("scanning podcast item: %w", err)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating podcast items: %w", err)
	}
	return items, nil
}

// DeletePodcastItem removes the podcast item with the given id.
func (s *SQLiteDatabase) DeletePodcastItem(id string) error {
	stmt, err := s.db.PrepareContext(context.Background(), fmt.Sprintf(`DELETE FROM %s WHERE id = ?`, defaultDatabaseName))
	if err != nil {
		return fmt.Errorf("preparing delete statement: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	_, err = stmt.ExecContext(context.Background(), id)
	if err != nil {
		return fmt.Errorf("failed to delete podcast item with id %s: %w", id, err)
	}
	return nil
}

// GetPodcastItemByID returns the podcast item with the given id, or an error if not found.
func (s *SQLiteDatabase) GetPodcastItemByID(id string) (*PodcastItem, error) {
	stmt, err := s.db.PrepareContext(context.Background(), fmt.Sprintf(`SELECT id, title, description, author, thumbnail, duration_in_milliseconds, video_url, audio_file_path, created_at, updated_at FROM %s WHERE id = ?`, defaultDatabaseName))
	if err != nil {
		return nil, fmt.Errorf("preparing select statement: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	item := &PodcastItem{}
	err = stmt.QueryRowContext(context.Background(), id).Scan(&item.ID, &item.Title, &item.Description, &item.Author, &item.Thumbnail, &item.DurationInMilliseconds, &item.VideoURL, &item.AudioFilePath, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("podcast item with id %s not found", id)
		}
		return nil, fmt.Errorf("scanning podcast item: %w", err)
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

// CloseConnection closes the database connection and clears the handle so a
// subsequent ensureOpen call will reopen it.
func (s *SQLiteDatabase) CloseConnection() error {
	if s.db == nil {
		return nil
	}
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("closing database connection: %w", err)
	}
	s.db = nil
	return nil
}

// DropDatabase closes the connection and removes the underlying database file.
func (s *SQLiteDatabase) DropDatabase() error {
	if s.db == nil {
		return fmt.Errorf("database connection is not initialized")
	}
	// Close the database connection before dropping it
	if err := s.CloseConnection(); err != nil {
		return err
	}
	// Remove the database file
	if err := os.Remove(s.connectionString); err != nil {
		return fmt.Errorf("removing database file: %w", err)
	}
	return nil
}

// GetJobByID returns the job with the given ID, or (nil, nil) if not found.
func (s *SQLiteDatabase) GetJobByID(id string) (*Job, error) {
	//nolint:gosec // G201: table name is a package constant
	query := fmt.Sprintf(
		`SELECT id, parent_url, video_url, title, stage, error_message, created_at, updated_at
		 FROM %s WHERE id = ?`, jobsTableName)
	rows, err := s.db.QueryContext(context.Background(), query, id)
	if err != nil {
		return nil, fmt.Errorf("querying job by id: %w", err)
	}
	defer func() { _ = rows.Close() }()
	jobs, err := scanJobs(rows)
	if err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		return nil, nil
	}
	return jobs[0], nil
}

// DeleteJob removes the job with the given ID. It is a no-op if the job does not exist.
func (s *SQLiteDatabase) DeleteJob(id string) error {
	//nolint:gosec // G201: table name is a package constant
	_, err := s.db.ExecContext(context.Background(),
		fmt.Sprintf(`DELETE FROM %s WHERE id = ?`, jobsTableName), id)
	if err != nil {
		return fmt.Errorf("deleting job: %w", err)
	}
	return nil
}

// UpsertJob inserts or replaces a download job row.
func (s *SQLiteDatabase) UpsertJob(job *Job) error {
	stmt, err := s.db.PrepareContext(context.Background(), fmt.Sprintf(
		`INSERT OR REPLACE INTO %s (id, parent_url, video_url, title, stage, error_message, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, jobsTableName))
	if err != nil {
		return fmt.Errorf("preparing upsert job statement: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	_, err = stmt.ExecContext(context.Background(),
		job.ID, job.ParentURL, job.VideoURL, job.Title,
		string(job.Stage), job.ErrorMessage,
		job.CreatedAt.UTC(), job.UpdatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("executing upsert job statement: %w", err)
	}
	return nil
}

// GetActiveJobs returns all non-terminal jobs plus failed/skipped jobs updated within
// retention. Done jobs are always excluded — a completed podcast item in the list is
// the visible record of success.
func (s *SQLiteDatabase) GetActiveJobs(retention time.Duration) ([]*Job, error) {
	cutoff := time.Now().UTC().Add(-retention)
	// Active (non-terminal) jobs are always returned. Failed/skipped are returned
	// only within the retention window. Done is never returned.
	// All values in the query are package-level constants, not user input.
	//nolint:gosec // G201: table name and stage values are package constants
	query := fmt.Sprintf(
		`SELECT id, parent_url, video_url, title, stage, error_message, created_at, updated_at
		 FROM %s
		 WHERE stage IN (%s)
		    OR (stage IN ('%s', '%s') AND updated_at >= ?)
		 ORDER BY updated_at DESC`,
		jobsTableName,
		stagePlaceholders(activeJobStages),
		JobStageFailed, JobStageSkipped,
	)
	rows, err := s.db.QueryContext(context.Background(), query, cutoff)
	if err != nil {
		return nil, fmt.Errorf("querying active jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanJobs(rows)
}

// FailInterruptedJobs marks any in-progress jobs as failed (interrupted by restart).
func (s *SQLiteDatabase) FailInterruptedJobs() (int, error) {
	active := stagePlaceholders(activeJobStages)
	result, err := s.db.ExecContext(context.Background(), fmt.Sprintf(
		`UPDATE %s SET stage = ?, error_message = ?, updated_at = ?
		 WHERE stage IN (%s)`, jobsTableName, active),
		string(JobStageFailed), "interrupted by restart", time.Now().UTC(),
	)
	if err != nil {
		return 0, fmt.Errorf("failing interrupted jobs: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected: %w", err)
	}
	return int(n), nil
}

// DeleteTerminalJobsBefore removes terminal jobs with updated_at before cutoff.
func (s *SQLiteDatabase) DeleteTerminalJobsBefore(cutoff time.Time) (int, error) {
	terminal := stagePlaceholders(terminalJobStages)
	result, err := s.db.ExecContext(context.Background(), fmt.Sprintf(
		`DELETE FROM %s WHERE stage IN (%s) AND updated_at < ?`, jobsTableName, terminal),
		cutoff.UTC(),
	)
	if err != nil {
		return 0, fmt.Errorf("deleting terminal jobs: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected: %w", err)
	}
	return int(n), nil
}

// DeleteDoneJobsBefore removes only 'done' jobs with updated_at before cutoff.
// This allows done jobs to be cleaned up on a shorter schedule than failed/skipped.
//
//nolint:gosec // G201: table name and stage values are package constants
func (s *SQLiteDatabase) DeleteDoneJobsBefore(cutoff time.Time) (int, error) {
	result, err := s.db.ExecContext(context.Background(), fmt.Sprintf(
		`DELETE FROM %s WHERE stage = '%s' AND updated_at < ?`, jobsTableName, JobStageDone),
		cutoff.UTC(),
	)
	if err != nil {
		return 0, fmt.Errorf("deleting done jobs: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected: %w", err)
	}
	return int(n), nil
}

// stagePlaceholders returns a comma-separated list of quoted stage values for use in SQL IN clauses.
func stagePlaceholders(stages []JobStage) string {
	quoted := make([]string, len(stages))
	for i, s := range stages {
		quoted[i] = "'" + string(s) + "'"
	}
	return strings.Join(quoted, ", ")
}

// scanJobs reads all Job rows from the given *sql.Rows.
func scanJobs(rows *sql.Rows) ([]*Job, error) {
	var jobs []*Job
	for rows.Next() {
		j := &Job{}
		var stage string
		if err := rows.Scan(&j.ID, &j.ParentURL, &j.VideoURL, &j.Title,
			&stage, &j.ErrorMessage, &j.CreatedAt, &j.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scanning job: %w", err)
		}
		j.Stage = JobStage(stage)
		j.CreatedAt = j.CreatedAt.UTC()
		j.UpdatedAt = j.UpdatedAt.UTC()
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating jobs: %w", err)
	}
	return jobs, nil
}
