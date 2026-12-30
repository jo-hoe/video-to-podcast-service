package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

// stubAPI starts an httptest server that emulates the API endpoints the UI calls.
// addItemStatus controls the status returned by POST v1/addItems (0 => 202).
func stubAPI(t *testing.T, items string, addItemStatus int) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/items", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if items == "" {
			items = "[]"
		}
		_, _ = w.Write([]byte(items))
	})
	mux.HandleFunc("/v1/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	})
	mux.HandleFunc("/v1/addItems", func(w http.ResponseWriter, _ *http.Request) {
		if addItemStatus == 0 {
			addItemStatus = http.StatusAccepted
		}
		w.WriteHeader(addItemStatus)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func newTestUIService(t *testing.T) *UIService {
	t.Helper()
	return NewUIService(stubAPI(t, "[]", http.StatusOK))
}

func TestHtmxAddItemHandler_MissingURL_Returns400(t *testing.T) {
	e := echo.New()
	svc := newTestUIService(t)

	req := httptest.NewRequest(http.MethodPost, "/htmx/addItem", strings.NewReader("url="))
	req.Header.Set(echo.HeaderContentType, "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	_ = svc.htmxAddItemHandler(ctx)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestHtmxAddItemHandler_APIError_Returns422(t *testing.T) {
	e := echo.New()
	// API rejects the URL (e.g. unsupported) -> UI surfaces 422.
	svc := NewUIService(stubAPI(t, "[]", http.StatusBadRequest))

	req := httptest.NewRequest(http.MethodPost, "/htmx/addItem", strings.NewReader("url=https://unsupported.example.com/video"))
	req.Header.Set(echo.HeaderContentType, "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	_ = svc.htmxAddItemHandler(ctx)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
}

func TestHtmxAddItemHandler_Success_Returns200(t *testing.T) {
	e := echo.New()
	svc := NewUIService(stubAPI(t, "[]", http.StatusAccepted))

	req := httptest.NewRequest(http.MethodPost, "/htmx/addItem", strings.NewReader("url=https://www.youtube.com/watch?v=abc"))
	req.Header.Set(echo.HeaderContentType, "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	_ = svc.htmxAddItemHandler(ctx)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Queued")
}

func TestHtmxItemsHandler_EmptyList_Returns200(t *testing.T) {
	e := echo.New()
	svc := NewUIService(stubAPI(t, "[]", http.StatusOK))
	svc.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/htmx/items", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestHtmxItemsHandler_RendersItems(t *testing.T) {
	e := echo.New()
	items := `[{"id":"1","title":"My Episode","author":"Me","duration_in_milliseconds":61000,"audio_file_path":"/media/Feed/ep.mp3","feed_link":"https://host/v1/feeds/Feed/rss.xml","audio_link":"https://host/v1/feeds/Feed/ep.mp3"}]`
	svc := NewUIService(stubAPI(t, items, http.StatusOK))
	svc.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/htmx/items", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "My Episode")
	assert.Contains(t, rec.Body.String(), "https://host/v1/feeds/Feed/rss.xml")
}

func TestIconHandler_Returns200(t *testing.T) {
	e := echo.New()
	svc := newTestUIService(t)
	svc.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/icon.svg", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get(echo.HeaderContentType), "image/svg+xml")
}

// TestHealthzHandler_DoesNotCallAPI verifies the UI health endpoint returns 200
// even when the API is unreachable, so an API outage cannot flap the UI's probes.
func TestHealthzHandler_DoesNotCallAPI(t *testing.T) {
	e := echo.New()
	// Point at an unroutable API to prove healthz never calls it.
	svc := NewUIService("http://127.0.0.1:0")
	svc.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}

// TestIndexHandler_DegradesWhenAPIDown verifies the index page still renders 200
// (empty list) when the API is unreachable, rather than returning a 500.
func TestIndexHandler_DegradesWhenAPIDown(t *testing.T) {
	e := echo.New()
	svc := NewUIService("http://127.0.0.1:0")
	svc.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/index.html", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestHtmxJobsHandler_EmptyList_Returns200(t *testing.T) {
	e := echo.New()
	svc := newTestUIService(t)
	svc.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/htmx/jobs", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestHtmxJobsHandler_RendersJobStage(t *testing.T) {
	e := echo.New()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/items", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	})
	mux.HandleFunc("/v1/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"j1","parent_url":"https://youtube.com/watch?v=abc","video_url":"https://youtube.com/watch?v=abc","title":"My Video","stage":"downloading","updated_at":"2026-01-01T00:00:00Z"}]`))
	})
	mux.HandleFunc("/v1/addItems", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	svc := NewUIService(srv.URL)
	svc.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/htmx/jobs", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "downloading")
	assert.Contains(t, rec.Body.String(), "My Video")
}
