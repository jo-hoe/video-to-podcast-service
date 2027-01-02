package database

import (
	"database/sql"
	"slices"
	"sync"
	"time"
)

// MockDatabase is an in-memory DatabaseService test double with optional function overrides.
type MockDatabase struct {
	mu                     sync.RWMutex
	Items                  map[string]*PodcastItem
	Jobs                   map[string]*Job
	CreatePodcastItemFunc  func(item *PodcastItem) error
	GetPodcastItemByIDFunc func(id string) (*PodcastItem, error)
	GetAllPodcastItemsFunc func() ([]*PodcastItem, error)
	DeletePodcastItemFunc  func(id string) error
}

// NewMockDatabase returns a MockDatabase with an initialized item and job store.
func NewMockDatabase() *MockDatabase {
	return &MockDatabase{
		Items: make(map[string]*PodcastItem),
		Jobs:  make(map[string]*Job),
	}
}

// InsertReplacePodcastItem stores the item, or delegates to CreatePodcastItemFunc if set.
func (m *MockDatabase) InsertReplacePodcastItem(item *PodcastItem) error {
	if m.CreatePodcastItemFunc != nil {
		return m.CreatePodcastItemFunc(item)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Items[item.ID] = item
	return nil
}

// GetPodcastItemByID returns the stored item, or delegates to GetPodcastItemByIDFunc if set.
func (m *MockDatabase) GetPodcastItemByID(id string) (*PodcastItem, error) {
	if m.GetPodcastItemByIDFunc != nil {
		return m.GetPodcastItemByIDFunc(id)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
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
	m.mu.RLock()
	defer m.mu.RUnlock()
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
	m.mu.Lock()
	defer m.mu.Unlock()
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

// UpsertJob inserts or replaces a job in the in-memory store.
func (m *MockDatabase) UpsertJob(job *Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *job
	m.Jobs[job.ID] = &cp
	return nil
}

// GetJobByID returns the job with the given ID, or (nil, nil) if not found.
func (m *MockDatabase) GetJobByID(id string) (*Job, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.Jobs[id]
	if !ok {
		return nil, nil
	}
	cp := *j
	return &cp, nil
}

// DeleteJob removes the job with the given ID.
func (m *MockDatabase) DeleteJob(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.Jobs, id)
	return nil
}

// GetActiveJobs returns non-terminal jobs plus failed/skipped jobs updated within retention.
// Done jobs are excluded.
func (m *MockDatabase) GetActiveJobs(retention time.Duration) ([]*Job, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cutoff := time.Now().UTC().Add(-retention)
	var jobs []*Job
	for _, j := range m.Jobs {
		active := !isTerminal(j.Stage)
		failedOrSkipped := (j.Stage == JobStageFailed || j.Stage == JobStageSkipped) && j.UpdatedAt.After(cutoff)
		if active || failedOrSkipped {
			cp := *j
			jobs = append(jobs, &cp)
		}
	}
	return jobs, nil
}

// FailInterruptedJobs marks all active jobs as failed.
func (m *MockDatabase) FailInterruptedJobs() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, j := range m.Jobs {
		if !isTerminal(j.Stage) {
			j.Stage = JobStageFailed
			j.ErrorMessage = "interrupted by restart"
			j.UpdatedAt = time.Now().UTC()
			n++
		}
	}
	return n, nil
}

// DeleteTerminalJobsBefore removes terminal jobs older than cutoff.
func (m *MockDatabase) DeleteTerminalJobsBefore(cutoff time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, j := range m.Jobs {
		if isTerminal(j.Stage) && j.UpdatedAt.Before(cutoff) {
			delete(m.Jobs, id)
			n++
		}
	}
	return n, nil
}

// DeleteDoneJobsBefore removes only 'done' jobs older than cutoff.
func (m *MockDatabase) DeleteDoneJobsBefore(cutoff time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, j := range m.Jobs {
		if j.Stage == JobStageDone && j.UpdatedAt.Before(cutoff) {
			delete(m.Jobs, id)
			n++
		}
	}
	return n, nil
}

// isTerminal reports whether a stage is terminal (done, failed, or skipped).
func isTerminal(s JobStage) bool {
	return slices.Contains(terminalJobStages, s)
}
