package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/shared/requestutil"
	"github.com/labstack/echo/v4"
)

// TestItemsHandler_LinksUsePublicBaseURL guards the deployment-critical property
// that feed/audio links are built from the configured public base URL, NOT from
// the (in-cluster) request host. The UI fetches this endpoint server-side, so the
// request host is the API service name; without publicBaseURL the links would
// point at the internal cluster address. Uses the REAL CoreService so the actual
// link-building code runs (the mock returns canned strings and cannot catch this).
func TestItemsHandler_LinksUsePublicBaseURL(t *testing.T) {
	// Configure the trusted public base URL, then clear it after the test.
	if err := requestutil.SetPublicBaseURL("https://podcast.example.com"); err != nil {
		t.Fatalf("SetPublicBaseURL: %v", err)
	}
	t.Cleanup(func() { _ = requestutil.SetPublicBaseURL("") })

	db := database.NewMockDatabase()
	db.Items["1"] = &database.PodcastItem{
		ID:            "1",
		Title:         "Ep",
		AudioFilePath: "/media/My Feed/ep_1.mp3",
	}
	coreSvc := core.NewCoreService(db, "/media", nil, nil, nil)
	svc := NewAPIService(coreSvc, "8080", 24*time.Hour)

	e := echo.New()
	// Simulate the UI's in-cluster call: request Host is the internal API service.
	req := httptest.NewRequest(http.MethodGet, "/"+ItemsPath, nil)
	req.Host = "release-video-to-podcast-service-api:8081"
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	if err := svc.itemsHandler(ctx); err != nil {
		t.Fatalf("itemsHandler: %v", err)
	}

	var items []Item
	if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}

	// The link MUST use the public host, never the internal request host.
	if !strings.HasPrefix(items[0].FeedLink, "https://podcast.example.com/") {
		t.Errorf("feed link does not use public base URL: %q", items[0].FeedLink)
	}
	if strings.Contains(items[0].FeedLink, "release-video-to-podcast-service-api") {
		t.Errorf("feed link leaked the internal request host: %q", items[0].FeedLink)
	}
	if !strings.HasPrefix(items[0].AudioLink, "https://podcast.example.com/") {
		t.Errorf("audio link does not use public base URL: %q", items[0].AudioLink)
	}
}
