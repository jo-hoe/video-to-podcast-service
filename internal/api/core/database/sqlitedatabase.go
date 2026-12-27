package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	// imported for side effect: registers the sqlite3 driver
	_ "github.com/mattn/go-sqlite3"
)

const (
	defaultDatabaseName     = "podcast_items"
	defaultDatabaseExt      = ".db"
	defaultDatabaseFileName = defaultDatabaseName + defaultDatabaseExt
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

// CreateDatabase ensures the connection is open and creates the podcast items table if absent.
func (s *SQLiteDatabase) CreateDatabase() (*sql.DB, error) {
	// Handle empty connection string by setting a default file-based database
	if s.connectionString == "" {
		s.connectionString = defaultDatabaseFileName
	}
	if err := s.ensureOpen(); err != nil {
		return nil, err
	}
	createTableStmt := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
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
	)`, defaultDatabaseName)
	if _, err := s.db.ExecContext(context.Background(), createTableStmt); err != nil {
		return nil, fmt.Errorf("creating podcast items table: %w", err)
	}
	return s.db, nil
}

// ensureOpen opens (and pings) the database connection if it is not already open.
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

// CloseConnection closes the database connection.
func (s *SQLiteDatabase) CloseConnection() error {
	if s.db == nil {
		return nil
	}
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("closing database connection: %w", err)
	}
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
