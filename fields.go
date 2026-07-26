package mock

import (
	"fmt"
	"strings"
)

// fieldPolicy is the allow-list of response body JSON paths a case or
// operation permits X-Mock-Fields to patch. "*" allows any body field.
type fieldPolicy struct {
	paths []string
}

func validateFieldPaths(paths []string) error {
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			return configFieldErr("responseFields", "field path must not be empty")
		}
		if trimmed != "*" && (strings.HasPrefix(trimmed, ".") || strings.HasSuffix(trimmed, ".") || strings.Contains(trimmed, "..")) {
			return configFieldErr("responseFields", fmt.Sprintf("field path %q is malformed", trimmed))
		}
	}
	return nil
}
