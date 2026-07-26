package mock

import "fmt"

// ConfigurationError describes one invalid piece of route/case declaration
// found while building the registry. Configuration errors are accumulated
// and returned together rather than failing on the first one, so a user can
// fix every problem in one pass instead of one at a time.
type ConfigurationError struct {
	Method  string
	Pattern string
	Case    string
	Field   string
	Message string
}

func (e *ConfigurationError) Error() string {
	switch {
	case e.Method != "" && e.Pattern != "" && e.Case != "":
		return fmt.Sprintf("%s %s: case %q: %s", e.Method, e.Pattern, e.Case, e.Message)
	case e.Method != "" && e.Pattern != "":
		return fmt.Sprintf("%s %s: %s", e.Method, e.Pattern, e.Message)
	case e.Field != "":
		return fmt.Sprintf("%s: %s", e.Field, e.Message)
	default:
		return e.Message
	}
}

func configErr(method, pattern, caseName, message string) error {
	return &ConfigurationError{Method: method, Pattern: pattern, Case: caseName, Message: message}
}

func configFieldErr(field, message string) error {
	return &ConfigurationError{Field: field, Message: message}
}
