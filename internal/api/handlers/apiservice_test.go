package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/download/downloader"
	"github.com/labstack/echo/v4"
)

// --- equalPath ---

func TestEqualPath_SamePaths_ReturnsTrue(t *testing.T) {
	if !equalPath("/foo/bar/baz.mp3", "/foo/bar/baz.mp3") {
		t.Error("expected equal paths to match")
	}
}

func TestEqualPath_DifferentPaths_ReturnsFalse(t *testing.T) {
	if equalPath("/foo/bar/a.mp3", "/foo/bar/b.mp3") {
		t.Error("expected different paths not to match")
	}
}

func TestEqualPath_TrailingSlashNormalized(t *testing.T) {
	if !equalPath("/foo/bar/", "/foo/bar") {
		t.Error("expected trailing slash to be normalized")
	}
}

func TestEqualPath_DoubleSeparatorNormalized(t *testing.T) {
	if !equalPath("/foo//bar/baz.mp3", "/foo/bar/baz.mp3") {
		t.Error("expected double separator to be normalized")
	}
}

func TestEqualPath_DotSegmentNormalized(t *testing.T) {
	if !equalPath("/foo/./bar/baz.mp3", "/foo/bar/baz.mp3") {
		t.Error("expected dot segment to be normalized")
	}
}

func TestEqualPath_EmptyStrings_ReturnsTrue(t *testing.T) {
	if !equalPath("", "") {
		t.Error("expected two empty paths to match")
	}
}

// --- getPathAttributeValue ---

func TestGetPathAttributeValue_MissingParam_ReturnsBadRequest(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	svc := newTestAPIService(newMockService())
	_, err := svc.getPathAttributeValue(ctx, "feedTitle")
	if err == nil {
		t.Fatal("expected error for missing param, got nil")
	}
	he, ok := err.(*echo.HTTPError)
	if !ok {
		t.Fatalf("expected *echo.HTTPError, got %T", err)
	}
	if he.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", he.Code)
	}
}

func TestGetPathAttributeValue_EncodedParam_IsDecoded(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)
	ctx.SetParamNames("feedTitle")
	ctx.SetParamValues("My%20Feed")

	svc := newTestAPIService(newMockService())
	got, err := svc.getPathAttributeValue(ctx, "feedTitle")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "My Feed" {
		t.Errorf("expected %q, got %q", "My Feed", got)
	}
}

func TestGetPathAttributeValue_PlainParam_ReturnedUnchanged(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)
	ctx.SetParamNames("feedTitle")
	ctx.SetParamValues("MyFeed")

	svc := newTestAPIService(newMockService())
	got, err := svc.getPathAttributeValue(ctx, "feedTitle")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "MyFeed" {
		t.Errorf("expected %q, got %q", "MyFeed", got)
	}
}

// --- probeHandler ---

func TestProbeHandler_Returns200(t *testing.T) {
	e := echo.New()
	svc := newTestAPIService(newMockService())

	req := httptest.NewRequest(http.MethodGet, "/"+ProbePath, nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	if err := svc.probeHandler(ctx); err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
}

// --- addItemsHandler ---

func addItemsRequest(e *echo.Echo, body string) (echo.Context, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(http.MethodPost, "/v1/addItems", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	return e.NewContext(req, rec), rec
}

func TestAddItemsHandler_InvalidBody_Returns400(t *testing.T) {
	e := echo.New()
	e.Validator = newRequestValidator()
	svc := newTestAPIService(newMockService())
	ctx, _ := addItemsRequest(e, `not json`)

	err := svc.addItemsHandler(ctx)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	he, ok := err.(*echo.HTTPError)
	if !ok {
		t.Fatalf("expected *echo.HTTPError, got %T", err)
	}
	if he.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", he.Code)
	}
}

func TestAddItemsHandler_MissingURLs_Returns400(t *testing.T) {
	e := echo.New()
	e.Validator = newRequestValidator()
	svc := newTestAPIService(newMockService())
	ctx, _ := addItemsRequest(e, `{}`)

	err := svc.addItemsHandler(ctx)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	he, ok := err.(*echo.HTTPError)
	if !ok {
		t.Fatalf("expected *echo.HTTPError, got %T", err)
	}
	if he.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", he.Code)
	}
}

func TestAddItemsHandler_DownloadSuccess_Returns202(t *testing.T) {
	e := echo.New()
	e.Validator = newRequestValidator()
	mock := newMockService()
	mock.DownloadItemsHandlerFunc = func(_ string) error { return nil }
	svc := newTestAPIService(mock)
	ctx, rec := addItemsRequest(e, `{"urls":["https://www.youtube.com/watch?v=abc"]}`)

	if err := svc.addItemsHandler(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusAccepted {
		t.Errorf("expected 202, got %d", rec.Code)
	}
}

// TestAddItemsHandler_VideoIsLive_Returns400 verifies that a live-video error from
// DownloadItemsHandler (which is now fully async and only returns synchronous
// rejections) is surfaced as a 400 failed_urls response. The 409 path no longer
// exists because live detection happens asynchronously and results in a skipped job.
func TestAddItemsHandler_VideoIsLive_Returns400(t *testing.T) {
	e := echo.New()
	e.Validator = newRequestValidator()
	mock := newMockService()
	mock.DownloadItemsHandlerFunc = func(_ string) error {
		return downloader.ErrVideoLive
	}
	svc := newTestAPIService(mock)
	ctx, _ := addItemsRequest(e, `{"urls":["https://www.youtube.com/watch?v=live123"]}`)

	err := svc.addItemsHandler(ctx)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	he, ok := err.(*echo.HTTPError)
	if !ok {
		t.Fatalf("expected *echo.HTTPError, got %T", err)
	}
	if he.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for failed URL, got %d", he.Code)
	}
}

func TestAddItemsHandler_GenericError_Returns400(t *testing.T) {
	e := echo.New()
	e.Validator = newRequestValidator()
	mock := newMockService()
	mock.DownloadItemsHandlerFunc = func(_ string) error {
		return errors.New("unsupported url")
	}
	svc := newTestAPIService(mock)
	ctx, _ := addItemsRequest(e, `{"urls":["https://unsupported.example.com/video"]}`)

	err := svc.addItemsHandler(ctx)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	he, ok := err.(*echo.HTTPError)
	if !ok {
		t.Fatalf("expected *echo.HTTPError, got %T", err)
	}
	if he.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", he.Code)
	}
}

// --- jobsHandler ---

func TestJobsHandler_EmptyList_Returns200(t *testing.T) {
	e := echo.New()
	svc := newTestAPIService(newMockService())

	req := httptest.NewRequest(http.MethodGet, "/v1/jobs", nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	if err := svc.jobsHandler(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
	if body := rec.Body.String(); body != "[]" && body != "[]\n" {
		t.Errorf("expected empty JSON array, got %q", body)
	}
}

func TestJobsHandler_ReturnsJobs(t *testing.T) {
	e := echo.New()
	mock := newMockService()
	db := mock.DatabaseService.(*database.MockDatabase) //nolint:errcheck // test assertion
	job, err := database.NewJob("https://youtube.com/watch?v=abc", "https://youtube.com/watch?v=abc", database.JobStageDownloading)
	if err != nil {
		t.Fatalf("failed to create job: %v", err)
	}
	job.Title = "My Video"
	if err := db.UpsertJob(job); err != nil {
		t.Fatalf("failed to upsert job: %v", err)
	}

	svc := newTestAPIService(mock)
	req := httptest.NewRequest(http.MethodGet, "/v1/jobs", nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)

	if err := svc.jobsHandler(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "My Video") {
		t.Errorf("expected job title in response, got: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "downloading") {
		t.Errorf("expected job stage in response, got: %s", rec.Body.String())
	}
}
