package database

import "database/sql"

// MockDatabase is an in-memory DatabaseService test double with optional function overrides.
type MockDatabase struct {
	Items                  map[string]*PodcastItem
	CreatePodcastItemFunc  func(item *PodcastItem) error
	GetPodcastItemByIDFunc func(id string) (*PodcastItem, error)
	GetAllPodcastItemsFunc func() ([]*PodcastItem, error)
	DeletePodcastItemFunc  func(id string) error
}

// NewMockDatabase returns a MockDatabase with an initialized item store.
func NewMockDatabase() *MockDatabase {
	return &MockDatabase{Items: make(map[string]*PodcastItem)}
}

// InsertReplacePodcastItem stores the item, or delegates to CreatePodcastItemFunc if set.
func (m *MockDatabase) InsertReplacePodcastItem(item *PodcastItem) error {
	if m.CreatePodcastItemFunc != nil {
		return m.CreatePodcastItemFunc(item)
	}
	m.Items[item.ID] = item
	return nil
}

// GetPodcastItemByID returns the stored item, or delegates to GetPodcastItemByIDFunc if set.
func (m *MockDatabase) GetPodcastItemByID(id string) (*PodcastItem, error) {
	if m.GetPodcastItemByIDFunc != nil {
		return m.GetPodcastItemByIDFunc(id)
	}
	item, ok := m.Items[id]
	if !ok {
		return nil, nil
	}
	return item, nil
}

// GetAllPodcastItems returns all stored items, or delegates to GetAllPodcastItemsFunc if set.
func (m *MockDatabase) GetAllPodcastItems() ([]*PodcastItem, error) {
	if m.GetAllPodcastItemsFunc != nil {
		return m.GetAllPodcastItemsFunc()
	}
	var items []*PodcastItem
	for _, item := range m.Items {
		items = append(items, item)
	}
	return items, nil
}

// DeletePodcastItem removes the item, or delegates to DeletePodcastItemFunc if set.
func (m *MockDatabase) DeletePodcastItem(id string) error {
	if m.DeletePodcastItemFunc != nil {
		return m.DeletePodcastItemFunc(id)
	}
	delete(m.Items, id)
	return nil
}

// InitializeDatabase is a no-op for the mock and returns a nil *sql.DB.
func (m *MockDatabase) InitializeDatabase() (*sql.DB, error) {
	return nil, nil
}

// CreateDatabase is a no-op for the mock and returns a nil *sql.DB.
func (m *MockDatabase) CreateDatabase() (*sql.DB, error) {
	return nil, nil
}

// DoesDatabaseExist always reports true for the mock.
func (m *MockDatabase) DoesDatabaseExist() bool {
	return true
}
