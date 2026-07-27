package mock

import (
	"encoding/json"
	"fmt"
	"path"

	"github.com/michaelolof/gofi"
)

// DocsUI selects which bundled documentation UI template to serve.
type DocsUI int

const (
	// DocsUISwagger serves Swagger UI.
	DocsUISwagger DocsUI = iota
	// DocsUIScalar serves Scalar.
	DocsUIScalar
	// DocsUIRedocly serves Redocly.
	DocsUIRedocly
	// DocsUIRapiDoc serves RapiDoc.
	DocsUIRapiDoc
	// DocsUIStoplight serves Stoplight Elements.
	DocsUIStoplight
)

// Docs configures OpenAPI 3.0.3 generation and browsable documentation,
// generated entirely from registered operation schemas — never from
// dynamic reply values, which are never invoked to infer a schema/example.
type Docs struct {
	Enabled bool
	Title   string
	Version string

	// Path is where the docs UI is served. Defaults to "/docs".
	Path string

	// SpecPath is where the generated OpenAPI JSON is served. Defaults to
	// Path + "/q/openapi". Unlike Path, this can live anywhere on the host
	// router; it is not forced under the UI path.
	SpecPath string

	UI DocsUI

	// Gofi, if set, is used verbatim instead of the fields above — the
	// advanced escape hatch for options this simplified config doesn't
	// expose. Setting it alongside Path/UI/Title/Version is not a
	// conflict: those fields are simply ignored in favor of Gofi.
	Gofi *gofi.DocsOptions
}

const docsSpecSuffix = "/q/openapi"

func registerDocs(router gofi.Router, d Docs, ops []operationDefinition) error {
	opts := d.Gofi
	if opts == nil {
		prefix := d.Path
		if prefix == "" {
			prefix = "/docs"
		}
		specPath := d.SpecPath
		if specPath == "" {
			specPath = path.Join(prefix, docsSpecSuffix)
		}
		if err := validateDocsPathCollisions(prefix, specPath, ops); err != nil {
			return err
		}
		opts = &gofi.DocsOptions{
			Info: gofi.DocsInfoOptions{Title: d.Title, Version: d.Version},
			Views: []gofi.DocsView{{
				RoutePrefix: prefix,
				Template:    uiTemplate(d.UI),
				DocsPath:    specPath,
			}},
		}
	} else if err := validateDocsViewsCollisions(*opts, ops); err != nil {
		return err
	}

	return serveDocs(router, *opts)
}

func validateDocsPathCollisions(prefix string, specPath string, ops []operationDefinition) error {
	for _, op := range ops {
		if op.key.pattern == prefix || op.key.pattern == specPath {
			return configFieldErr("docs", fmt.Sprintf("docs path %q collides with a registered mock route", op.key.pattern))
		}
	}
	return nil
}

func validateDocsViewsCollisions(opts gofi.DocsOptions, ops []operationDefinition) error {
	for _, view := range opts.Views {
		if view.RoutePrefix == "" {
			continue
		}
		specPath := view.DocsPath
		if specPath == "" {
			specPath = path.Join(view.RoutePrefix, docsSpecSuffix)
		}
		if err := validateDocsPathCollisions(view.RoutePrefix, specPath, ops); err != nil {
			return err
		}
	}
	return nil
}

func serveDocs(router gofi.Router, opts gofi.DocsOptions) error {
	master := gofi.OpenAPISpec(router, opts)
	for _, view := range opts.Views {
		if view.RoutePrefix == "" {
			continue
		}
		viewOpt := view
		specPath := viewOpt.DocsPath
		if specPath == "" {
			specPath = path.Join(viewOpt.RoutePrefix, docsSpecSuffix)
		}

		var specJSON []byte
		router.Get(specPath, gofi.RouteOptions{
			Handler: func(c gofi.Context) error {
				if specJSON == nil {
					filtered := master.FilterByRoutePrefix(viewOpt.RoutePrefix)
					var err error
					specJSON, err = json.Marshal(filtered)
					if err != nil {
						return err
					}
				}
				return c.SendBytes(200, specJSON)
			},
		})

		var html []byte
		router.Get(viewOpt.RoutePrefix, gofi.RouteOptions{
			Handler: func(c gofi.Context) error {
				if html == nil {
					tpl := viewOpt.Template
					if tpl == nil {
						tpl = gofi.SwaggerTemplate()
					}
					html = tpl.HTML(specPath)
				}
				c.Writer().Header().Set("Content-Type", "text/html")
				return c.SendBytes(200, html)
			},
		})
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
