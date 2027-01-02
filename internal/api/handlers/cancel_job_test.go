package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestCancelJobHandler_Success(t *testing.T) {
	e := echo.New()
	mock := newMockService()
	mock.CancelJobFunc = func(_ string) error { return nil }
	svc := newTestAPIService(mock)

	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)
	ctx.SetParamNames("jobID")
	ctx.SetParamValues("some-job-id")

	if err := svc.cancelJobHandler(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
}

func TestCancelJobHandler_NotFound(t *testing.T) {
	e := echo.New()
	mock := newMockService()
	mock.CancelJobFunc = func(_ string) error { return errors.New("job not found") }
	svc := newTestAPIService(mock)

	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)
	ctx.SetParamNames("jobID")
	ctx.SetParamValues("unknown-id")

	err := svc.cancelJobHandler(ctx)
	assertHTTPError(t, err, http.StatusNotFound)
}

func TestCancelJobHandler_MissingID(t *testing.T) {
	e := echo.New()
	svc := newTestAPIService(newMockService())

	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	rec := httptest.NewRecorder()
	ctx := e.NewContext(req, rec)
	// No jobID param set — empty string
	ctx.SetParamNames("jobID")
	ctx.SetParamValues("")

	err := svc.cancelJobHandler(ctx)
	assertHTTPError(t, err, http.StatusBadRequest)
}
