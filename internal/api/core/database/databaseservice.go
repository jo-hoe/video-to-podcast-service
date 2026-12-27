package database

import "database/sql"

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
}
