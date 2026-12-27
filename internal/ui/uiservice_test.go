package ui

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

func newRedirectTestService() *UIService {
	// Root redirect does not call the API; a dummy base URL is sufficient.
	return NewUIService("http://api.invalid")
}

func TestRootRedirectHandler_NoError(t *testing.T) {
	e := echo.New()
	uiService := newRedirectTestService()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := uiService.rootRedirectHandler(c)
	assert.NoError(t, err)
}

func TestRootRedirectHandler_StatusMovedPermanently(t *testing.T) {
	e := echo.New()
	uiService := newRedirectTestService()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	_ = uiService.rootRedirectHandler(c)
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
}

func TestRootRedirectHandler_LocationHeaderIndex(t *testing.T) {
	e := echo.New()
	uiService := newRedirectTestService()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	_ = uiService.rootRedirectHandler(c)
	assert.Equal(t, "/index.html", rec.Header().Get("Location"))
}

func TestRootRedirectIntegration_StatusMovedPermanently(t *testing.T) {
	e := echo.New()
	uiService := newRedirectTestService()
	uiService.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
}

func TestRootRedirectIntegration_LocationHeaderIndex(t *testing.T) {
	e := echo.New()
	uiService := newRedirectTestService()
	uiService.SetUIRoutes(e)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	assert.Equal(t, "/index.html", rec.Header().Get("Location"))
}
