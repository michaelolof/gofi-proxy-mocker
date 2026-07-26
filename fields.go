package mock

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/michaelolof/gofi"
	"github.com/michaelolof/gofi-proxy-mocker/internal/reflectutil"
)

// fieldPolicy is the allow-list of response body JSON paths a case or
// operation permits X-Mock-Fields to patch. "*" allows any declared body
// field.
type fieldPolicy struct {
	paths    []string
	allowAll bool
}

func fieldPolicyFromPaths(paths []string) fieldPolicy {
	var out fieldPolicy
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "*" {
			out.allowAll = true
			continue
		}
		if p != "" {
			out.paths = append(out.paths, p)
		}
	}
	return out
}

func effectiveFieldPolicy(operation, casePolicy fieldPolicy) fieldPolicy {
	switch {
	case casePolicy.empty():
		return operation
	case operation.empty():
		return casePolicy
	case operation.allowAll:
		return casePolicy
	case casePolicy.allowAll:
		return operation
	default:
		seen := make(map[string]struct{}, len(casePolicy.paths))
		for _, path := range casePolicy.paths {
			seen[path] = struct{}{}
		}
		var out fieldPolicy
		for _, path := range operation.paths {
			if _, ok := seen[path]; ok {
				out.paths = append(out.paths, path)
			}
		}
		return out
	}
}

func (p fieldPolicy) empty() bool {
	return !p.allowAll && len(p.paths) == 0
}

func (p fieldPolicy) allowsExact(path string) bool {
	if p.allowAll {
		return true
	}
	for _, allowed := range p.paths {
		if allowed == path {
			return true
		}
	}
	return false
}

func (p fieldPolicy) hasDescendant(path string) bool {
	if p.allowAll {
		return true
	}
	prefix := path + "."
	for _, allowed := range p.paths {
		if strings.HasPrefix(allowed, prefix) {
			return true
		}
	}
	return false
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

func validateResponseFieldPolicyForType(responseType reflect.Type, policy fieldPolicy) error {
	if policy.empty() || responseType == nil {
		return nil
	}
	responseType = derefType(responseType)
	if responseType == nil || responseType.Kind() != reflect.Struct {
		return fmt.Errorf("mock: response fields require a struct response wrapper, got %v", responseType)
	}
	bodyField, ok := responseType.FieldByName("Body")
	if !ok || !bodyField.IsExported() {
		return errors.New("mock: response fields require an exported Body field on the response wrapper")
	}
	bodyType := derefType(bodyField.Type)
	if bodyType == nil || bodyType.Kind() != reflect.Struct {
		return fmt.Errorf("mock: response fields support only object bodies in v1, got %v", bodyField.Type)
	}
	if policy.allowAll {
		return nil
	}
	for _, path := range policy.paths {
		if err := validateJSONFieldPath(bodyType, path); err != nil {
			return err
		}
	}
	return nil
}

func validateJSONFieldPath(bodyType reflect.Type, path string) error {
	current := bodyType
	parts := strings.Split(path, ".")
	for i, part := range parts {
		field, ok := lookupJSONField(current, part)
		if !ok {
			return fmt.Errorf("mock: response field path %q references unknown JSON field %q on %s", path, part, current)
		}
		current = derefType(field.Type)
		if i == len(parts)-1 {
			return nil
		}
		if current == nil || current.Kind() != reflect.Struct {
			return fmt.Errorf("mock: response field path %q cannot descend through %s", path, field.Type)
		}
	}
	return nil
}

func decodeFieldHeader(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, errors.New("header must be exactly one JSON object")
	}
	obj, err := readJSONObject(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return nil, errors.New("header must contain exactly one JSON object")
		}
		return nil, err
	}
	return obj, nil
}

func readJSONObject(dec *json.Decoder) (map[string]any, error) {
	obj := make(map[string]any)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("object keys must be strings")
		}
		if _, exists := obj[key]; exists {
			return nil, fmt.Errorf("duplicate object key %q", key)
		}
		value, err := readJSONValue(dec)
		if err != nil {
			return nil, err
		}
		obj[key] = value
	}
	end, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := end.(json.Delim)
	if !ok || delim != '}' {
		return nil, errors.New("object was not closed properly")
	}
	return obj, nil
}

func readJSONArray(dec *json.Decoder) ([]any, error) {
	var out []any
	for dec.More() {
		value, err := readJSONValue(dec)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	end, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := end.(json.Delim)
	if !ok || delim != ']' {
		return nil, errors.New("array was not closed properly")
	}
	return out, nil
}

func readJSONValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			return readJSONObject(dec)
		case '[':
			return readJSONArray(dec)
		default:
			return nil, fmt.Errorf("unexpected JSON delimiter %q", v)
		}
	default:
		return v, nil
	}
}

func applyResponseFieldPatch(value any, policy fieldPolicy, decoded map[string]any) (any, error) {
	if policy.empty() {
		return nil, errors.New("response fields are not allowed for this matched case")
	}
	if value == nil {
		return nil, errors.New("response fields require a non-nil response value")
	}

	cloned := reflectutil.Clone(value)
	rv := reflect.ValueOf(cloned)
	if rv.Kind() != reflect.Struct {
		return nil, errors.New("response fields require a struct response wrapper")
	}
	ptr := reflect.New(rv.Type())
	ptr.Elem().Set(rv)

	bodyField := ptr.Elem().FieldByName("Body")
	if !bodyField.IsValid() || !bodyField.CanSet() {
		return nil, errors.New("response fields require an exported Body field on the response wrapper")
	}
	if err := applyJSONObjectToBody(bodyField, decoded, policy, ""); err != nil {
		return nil, err
	}

	return ptr.Elem().Interface(), nil
}

func applyJSONObjectToBody(target reflect.Value, decoded map[string]any, policy fieldPolicy, prefix string) error {
	target = ensureStructTarget(target)
	if !target.IsValid() {
		return errors.New("response fields require an object Body")
	}
	if target.Kind() != reflect.Struct {
		return fmt.Errorf("response fields support only object bodies in v1, got %s", target.Type())
	}

	for key, raw := range decoded {
		field, ok := lookupJSONField(target.Type(), key)
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if !ok {
			return fmt.Errorf("field %q is not declared on the response body", path)
		}

		dst := target.FieldByIndex(field.Index)
		if !dst.CanSet() {
			return fmt.Errorf("field %q cannot be modified", path)
		}

		nestedObj, isObject := raw.(map[string]any)
		dstType := derefType(dst.Type())
		canDescend := dstType != nil && dstType.Kind() == reflect.Struct

		switch {
		case isObject && canDescend && !policy.allowsExact(path):
			if !policy.hasDescendant(path) && !policy.allowAll {
				return fmt.Errorf("field %q is not allowed", path)
			}
			if err := applyJSONObjectToBody(dst, nestedObj, policy, path); err != nil {
				return err
			}
		default:
			if !policy.allowsExact(path) {
				return fmt.Errorf("field %q is not allowed", path)
			}
			if err := assignJSONValue(dst, raw, path); err != nil {
				return err
			}
		}
	}
	return nil
}

func ensureStructTarget(v reflect.Value) reflect.Value {
	if !v.IsValid() {
		return reflect.Value{}
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			elem := reflect.New(v.Type().Elem())
			v.Set(elem)
		}
		return ensureStructTarget(v.Elem())
	}
	return v
}

func assignJSONValue(dst reflect.Value, raw any, path string) error {
	data, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("field %q: %w", path, err)
	}

	target := reflect.New(dst.Type())
	if err := json.Unmarshal(data, target.Interface()); err != nil {
		return fmt.Errorf("field %q: %w", path, err)
	}
	dst.Set(target.Elem())
	return nil
}

func lookupJSONField(t reflect.Type, jsonName string) (reflect.StructField, bool) {
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		name, ok := fieldJSONName(field)
		if !ok {
			continue
		}
		if name == jsonName {
			return field, true
		}
	}
	return reflect.StructField{}, false
}

func fieldJSONName(field reflect.StructField) (string, bool) {
	tag := field.Tag.Get("json")
	if tag == "-" {
		return "", false
	}
	name := strings.Split(tag, ",")[0]
	if name == "" {
		name = field.Name
	}
	return name, true
}

func badFieldHeader(message string) error {
	return gofi.NewHTTPError(400, message)
}
