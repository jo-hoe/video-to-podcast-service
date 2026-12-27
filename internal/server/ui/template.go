package ui

import (
	"embed"
	"fmt"
	"html/template"
	"io"

	"github.com/labstack/echo/v4"
)

const viewsPattern = "views/*.html"

var (
	//go:embed views/*.html views/*.svg
	templateFS embed.FS
)

// Template is an echo renderer backed by the embedded HTML templates.
type Template struct {
	templates *template.Template
}

// Render renders the named template with the given data to w.
func (t *Template) Render(w io.Writer, name string, data interface{}, _ echo.Context) error {
	if err := t.templates.ExecuteTemplate(w, name, data); err != nil {
		return fmt.Errorf("executing template %q: %w", name, err)
	}
	return nil
}
