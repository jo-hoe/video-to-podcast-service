// Package httpserver provides shared echo setup used by both the API and UI servers.
package httpserver

import (
	"log/slog"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

// New creates an echo instance with the shared middleware stack: a request logger
// (skipping /health and /probe), panic recovery, and trailing-slash removal.
func New() *echo.Echo {
	e := echo.New()
	e.Use(requestLogger())
	e.Use(middleware.Recover())
	e.Pre(middleware.RemoveTrailingSlash())
	return e
}

// requestLogger is a minimal request logger that records method, uri, status,
// latency, and user agent, skipping the /health and /probe endpoints.
func requestLogger() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			path := c.Request().URL.Path
			if path == "/health" || path == "/probe" {
				return next(c)
			}
			start := time.Now()
			err := next(c)
			req := c.Request()
			res := c.Response()
			slog.Info("request",
				"time", start.Format(time.RFC3339),
				"method", req.Method,
				"uri", req.URL.RequestURI(),
				"status", res.Status,
				"latency", time.Since(start),
				"user_agent", req.UserAgent(),
				"remote_ip", c.RealIP(),
			)
			return err
		}
	}
}
