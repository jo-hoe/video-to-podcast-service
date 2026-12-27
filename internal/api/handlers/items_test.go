package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/labstack/echo/v4"
)

func TestItemsHandler_ReturnsSortedCappedJSON(t *testing.T) {
	e := echo.New()
	mock := newMockService()
	db := database.NewMockDatabase()
	older := &database.PodcastItem{ID: "old", Title: "Older", UpdatedAt: time.Now().Add(-time.Hour)}
	newer := &database.PodcastItem{ID: "new", Title: "Newer", UpdatedAt: time.Now()}
	db.Items[older.ID] = older
	db.Items[newer.ID] = newer
	mock.DatabaseService = db
	svc := newTestAPIService(mock)

	req := httptest.NewRequest(http.MethodGet, "/"+ItemsPath, nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	if err := svc.itemsHandler(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var items []Item
	if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	if items[0].ID != "new" || items[1].ID != "old" {
		t.Errorf("items not sorted newest-first: %q, %q", items[0].ID, items[1].ID)
	}
}

func TestItemsHandler_EmptyDB_ReturnsEmptyArray(t *testing.T) {
	e := echo.New()
	svc := newTestAPIService(newMockService())

	req := httptest.NewRequest(http.MethodGet, "/"+ItemsPath, nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	if err := svc.itemsHandler(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Errorf("expected empty JSON array, got %q", got)
	}
}
