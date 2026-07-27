package mock

import "strings"

// Inspection is a read-only snapshot of the compiled mock server.

type Inspection struct {
	Operations []OperationInspection
	Focus      FocusInspection
	Fallback   string
	Docs       DocsInspection
	Unsafe     UnsafeInspection
}

// OperationInspection describes one compiled operation.
type OperationInspection struct {
	Method     string
	Pattern    string
	ID         string
	Summary    string
	Tags       []string
	Deprecated bool
	Hidden     bool
	Cases      []CaseInspection
}

// CaseInspection describes one compiled case.
type CaseInspection struct {
	Name      string
	Tags      []string
	IsDefault bool
}

// FocusInspection describes the compiled focus state.
type FocusInspection struct {
	Active      bool
	Selectors   []string
	ExcludedOps int
	Production  bool
}

// DocsInspection describes docs-serving state.
type DocsInspection struct {
	Enabled  bool
	Path     string
	SpecPath string
}

// UnsafeInspection describes which request-controlled unsafe features are enabled.
type UnsafeInspection struct {
	ResponseFields bool
	Behaviors      bool
	Focus          bool
}

// Inspect returns a read-only snapshot of the compiled operations and
// enabled features.
func (s *Server) Inspect() Inspection {
	if s == nil {
		return Inspection{}
	}

	out := Inspection{
		Operations: make([]OperationInspection, 0, len(s.ops)),
		Focus: FocusInspection{
			Active:      len(s.focus) > 0,
			Selectors:   cloneStrings(s.focus),
			ExcludedOps: s.focusExcludedOps,
			Production:  s.production,
		},
		Fallback: fallbackKind(s.fallback),
		Docs: DocsInspection{
			Enabled:  s.docs.Enabled,
			Path:     docsPath(s.docs),
			SpecPath: docsSpecPath(s.docs),
		},
		Unsafe: UnsafeInspection{
			ResponseFields: s.responseFields.Enabled,
			Behaviors:      s.behaviors != nil,
			Focus:          len(s.focus) > 0,
		},
	}

	for _, op := range s.ops {
		item := OperationInspection{
			Method:     op.key.method,
			Pattern:    op.key.pattern,
			ID:         op.info.ID,
			Summary:    op.info.Summary,
			Tags:       cloneStrings(op.info.Tags),
			Deprecated: op.info.Deprecated,
			Hidden:     op.info.Hidden,
			Cases:      make([]CaseInspection, 0, len(op.cases)),
		}
		for _, c := range op.cases {
			item.Cases = append(item.Cases, CaseInspection{
				Name:      c.name,
				Tags:      cloneStrings(c.tags),
				IsDefault: c.isDefault,
			})
		}
		out.Operations = append(out.Operations, item)
	}
	return out
}

func fallbackKind(f Fallback) string {
	switch f.(type) {
	case nil:
		return "none"
	case *proxyFallback:
		return "proxy"
	case FallbackFunc:
		return "custom"
	default:
		return "custom"
	}
}

func docsPath(d Docs) string {
	if !d.Enabled {
		return ""
	}
	if d.Gofi != nil && len(d.Gofi.Views) > 0 {
		return d.Gofi.Views[0].RoutePrefix
	}
	if d.Path == "" {
		return "/docs"
	}
	return d.Path
}

func docsSpecPath(d Docs) string {
	if !d.Enabled {
		return ""
	}
	if d.Gofi != nil && len(d.Gofi.Views) > 0 {
		if d.Gofi.Views[0].DocsPath != "" {
			return d.Gofi.Views[0].DocsPath
		}
		return pathJoinDocSpec(d.Gofi.Views[0].RoutePrefix)
	}
	if d.SpecPath != "" {
		return d.SpecPath
	}
	return pathJoinDocSpec(docsPath(d))
}

func pathJoinDocSpec(prefix string) string {
	if prefix == "" {
		prefix = "/docs"
	}
	return strings.TrimRight(prefix, "/") + docsSpecSuffix
}
