package mock

import (
	"fmt"

	"github.com/michaelolof/gofi"
)

// DocsUI selects which bundled documentation UI template to serve.
type DocsUI int

const (
	DocsUISwagger DocsUI = iota
	DocsUIScalar
	DocsUIRedocly
	DocsUIRapiDoc
	DocsUIStoplight
)

// Docs configures OpenAPI 3.0.3 generation and browsable documentation,
// generated entirely from registered operation schemas — never from
// dynamic reply values, which are never invoked to infer a schema/example.
type Docs struct {
	Enabled bool
	Title   string
	Version string

	// Path is where the docs UI (and, under it, the JSON spec) are served.
	// Defaults to "/docs".
	Path string

	UI DocsUI

	// Gofi, if set, is used verbatim instead of the fields above — the
	// advanced escape hatch for options this simplified config doesn't
	// expose. Setting it alongside Path/UI/Title/Version is not a
	// conflict: those fields are simply ignored in favor of Gofi.
	Gofi *gofi.DocsOptions
}

const docsSpecSuffix = "/q/openapi" // fixed by gofi.ServeDocs; not independently configurable.

func registerDocs(router gofi.Router, d Docs, ops []operationDefinition) error {
	opts := d.Gofi
	if opts == nil {
		prefix := d.Path
		if prefix == "" {
			prefix = "/docs"
		}
		if err := validateDocsPathCollisions(prefix, ops); err != nil {
			return err
		}
		computed := gofi.DocsOptions{
			Info:  gofi.DocsInfoOptions{Title: d.Title, Version: d.Version},
			Views: []gofi.DocsView{{RoutePrefix: prefix, Template: uiTemplate(d.UI)}},
		}
		opts = &computed
	}
	return gofi.ServeDocs(router, *opts)
}

func validateDocsPathCollisions(prefix string, ops []operationDefinition) error {
	specPath := prefix + docsSpecSuffix
	for _, op := range ops {
		if op.key.pattern == prefix || op.key.pattern == specPath {
			return configFieldErr("docs", fmt.Sprintf("docs path %q collides with a registered mock route", op.key.pattern))
		}
	}
	return nil
}

func uiTemplate(ui DocsUI) gofi.DocsUiTemplate {
	switch ui {
	case DocsUIScalar:
		return gofi.ScalarTemplate(nil)
	case DocsUIRedocly:
		return gofi.RedoclyTemplate()
	case DocsUIRapiDoc:
		return gofi.RapidDoc()
	case DocsUIStoplight:
		return gofi.StopLight()
	default:
		return gofi.SwaggerTemplate()
	}
}
