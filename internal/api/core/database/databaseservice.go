package database

import (
	"database/sql"
	"time"
)

// DatabaseService abstracts podcast item persistence operations.
//
//nolint:revive // name is part of the public API used across many packages; renaming is out of scope
type DatabaseService interface {
	InitializeDatabase() (*sql.DB, error)
	CreateDatabase() (*sql.DB, error)
	DoesDatabaseExist() bool

	InsertReplacePodcastItem(item *PodcastItem) error // CreatePodcastItem creates a new podcast item in the database and overwrites it if it already exists.
	GetAllPodcastItems() ([]*PodcastItem, error)
	DeletePodcastItem(id string) error
	GetPodcastItemByID(id string) (*PodcastItem, error)

	// UpsertJob inserts or replaces a download job row.
	UpsertJob(job *Job) error
	// GetJobByID returns the job with the given ID, or (nil, nil) if not found.
	GetJobByID(id string) (*Job, error)
	// DeleteJob removes the job with the given ID. It is a no-op if the job does not exist.
	DeleteJob(id string) error
	// GetActiveJobs returns all non-terminal jobs plus non-done terminal jobs updated within the retention window.
	// 'done' jobs are always excluded — successful jobs are represented by their podcast item in the list.
	GetActiveJobs(retention time.Duration) ([]*Job, error)
	// FailInterruptedJobs marks any in-progress jobs as failed (e.g. interrupted by a restart).
	// Returns the number of rows updated.
	FailInterruptedJobs() (int, error)
	// DeleteTerminalJobsBefore removes terminal (done/failed/skipped) jobs older than cutoff.
	// Returns the number of rows deleted.
	DeleteTerminalJobsBefore(cutoff time.Time) (int, error)
	// DeleteDoneJobsBefore removes only 'done' jobs older than cutoff for the short-lived cleanup.
	// Returns the number of rows deleted.
	DeleteDoneJobsBefore(cutoff time.Time) (int, error)
}
