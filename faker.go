package mock

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	fakerv4 "github.com/go-faker/faker/v4"
	"github.com/michaelolof/gofi-proxy-mocker/internal/reflectutil"
)

// FakeMode selects which fields are eligible for generation.
type FakeMode string

const (
	// FakeTagged fills only exported fields carrying a non-skip `faker`
	// struct tag. Untagged fields are never touched.
	FakeTagged FakeMode = "tagged"

	// FakeZeroValues fills every eligible zero-valued exported field,
	// tagged or not. `faker:"-"` still means an absolute skip.
	FakeZeroValues FakeMode = "zeroValues"
)

// FakeOptions narrows which field paths a fake pass may touch. Paths use
// exported Go field names joined by '.', e.g. "Body.Profile.Email".
type FakeOptions struct {
	Only   []string
	Except []string
}

// FakeOption configures a FakeOptions.
type FakeOption func(*FakeOptions)

// Only limits eligible fields to exactly these paths.
func Only(fieldPaths ...string) FakeOption {
	return func(o *FakeOptions) { o.Only = append(o.Only, fieldPaths...) }
}

// Except removes these paths from the eligible set.
func Except(fieldPaths ...string) FakeOption {
	return func(o *FakeOptions) { o.Except = append(o.Except, fieldPaths...) }
}

// FakePolicy is one resolved fake-data policy: a mode plus its Only/Except
// restriction. Build one with TaggedFields or ZeroValues.
type FakePolicy struct {
	Mode    FakeMode
	Options FakeOptions
}

// TaggedFields builds a policy that fills only non-skip tagged fields.
func TaggedFields(options ...FakeOption) FakePolicy { return buildPolicy(FakeTagged, options) }

// ZeroValues builds a policy that fills every eligible zero field.
func ZeroValues(options ...FakeOption) FakePolicy { return buildPolicy(FakeZeroValues, options) }

func buildPolicy(mode FakeMode, options []FakeOption) FakePolicy {
	var o FakeOptions
	for _, opt := range options {
		opt(&o)
	}
	return FakePolicy{Mode: mode, Options: o}
}

// StructFaker fills target (always a pointer) with generated data. The
// built-in adapter wraps github.com/go-faker/faker/v4; a custom engine can
// be supplied through FakerConfig.Engine for deterministic or
// domain-specific generation.
type StructFaker interface {
	Fill(target any, options FakeOptions) error
}

// FakeProvider registers one custom go-faker tag provider during startup.
// Providers are process-global because the upstream faker dependency keeps a
// package-level registry; once a tag is registered it remains registered for
// the life of the process. This library therefore only applies provider
// registration during New/Mount-time configuration and rejects conflicts
// rather than silently overwriting an existing tag.
type FakeProvider struct {
	Tag      string
	Provider func(reflect.Value) (any, error)
}

// FakerConfig is the server-level default fake-data policy, used only when
// neither the matched case nor its operation declared their own policy via
// Fake(...).
type FakerConfig struct {
	Enabled bool
	Mode    FakeMode
	Options FakeOptions

	// Providers registers custom faker tag providers once, during startup.
	// The upstream dependency stores them in a process-global registry, so
	// repeated registration of the same tag is rejected.
	Providers []FakeProvider

	// Engine overrides the default go-faker/faker/v4 adapter. Nil uses the
	// default. The default engine intentionally makes no deterministic seed
	// promise because go-faker/v4 does not expose an isolated per-engine
	// random source through this API surface.
	Engine StructFaker
}

// defaultStructFaker adapts github.com/go-faker/faker/v4. faker/v4 keeps
// package-level generator/provider state and can panic on shapes it
// doesn't support (e.g. some interface/map fields); panics are converted
// into ordinary errors at this boundary so a bad response schema never
// crashes a request.
type defaultStructFaker struct{}

func (defaultStructFaker) Fill(target any, _ FakeOptions) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mock: faker panicked generating %T: %v", target, r)
		}
	}()
	return fakerv4.FakeData(target)
}

func engineOrDefault(engine StructFaker) StructFaker {
	if engine == nil {
		return defaultStructFaker{}
	}
	return engine
}

// choosePolicies returns explicit if non-empty, else fallback — rule 1 of
// the faker precedence chain (explicit reply wrapper policy overrides
// case/operation/server defaults, in that order).
func choosePolicies(explicit, fallback []FakePolicy) []FakePolicy {
	if len(explicit) > 0 {
		return explicit
	}
	return fallback
}

// fakedResolver is implemented by FakedValue[T]; it is how the type-erased
// request pipeline (gofi.go) resolves a lazy recipe without needing to name
// T again.
type fakedResolver interface {
	resolveFaked(engine StructFaker, fallback []FakePolicy) (any, error)
}

type fakeTypeCarrier interface {
	fakeResultType() reflect.Type
}

// FakedValue is an opaque, lazy fake-data recipe. gofi only ever receives
// the resolved concrete T, never this wrapper. Build one with Faked,
// FakedWith, FakeList, or FakeSlice.
type FakedValue[T any] struct {
	resolve    func(engine StructFaker, fallback []FakePolicy) (T, error)
	resultType reflect.Type
}

func (f FakedValue[T]) resolveFaked(engine StructFaker, fallback []FakePolicy) (any, error) {
	return f.resolve(engine, fallback)
}

func (f FakedValue[T]) fakeResultType() reflect.Type {
	return f.resultType
}

// Faked generates a fresh value of base's type per request and merges
// eligible generated fields into a clone of base; base's own non-zero
// fields always win.
func Faked[T any](base T, policies ...FakePolicy) FakedValue[T] {
	return FakedValue[T]{resultType: reflect.TypeFor[T](), resolve: func(engine StructFaker, fallback []FakePolicy) (T, error) {
		return fakeMergeTyped(base, engine, choosePolicies(policies, fallback))
	}}
}

// FakedWith generates and merges like Faked, starting from a zero value,
// then runs override last — the only way to intentionally assign a real Go
// zero value (false, 0, "", nil) after generation.
func FakedWith[T any](override func(*T), policies ...FakePolicy) FakedValue[T] {
	return FakedValue[T]{resultType: reflect.TypeFor[T](), resolve: func(engine StructFaker, fallback []FakePolicy) (T, error) {
		var base T
		v, err := fakeMergeTyped(base, engine, choosePolicies(policies, fallback))
		if err != nil {
			return v, err
		}
		if override != nil {
			if err := runFakeOverride("FakedWith", func() { override(&v) }); err != nil {
				var zero T
				return zero, err
			}
		}
		return v, nil
	}}
}

// maxFakeListLength bounds FakeList/FakeSlice counts so a typo (or a
// request-derived count, if a caller builds one dynamically) can't try to
// generate an unreasonable number of elements.
const maxFakeListLength = 10000

// FakeList generates a fresh []T of the given length, independently for
// each element, then runs override(index, &element) for each.
func FakeList[T any](count int, override func(int, *T), policies ...FakePolicy) FakedValue[[]T] {
	return FakedValue[[]T]{resultType: reflect.TypeFor[[]T](), resolve: func(engine StructFaker, fallback []FakePolicy) ([]T, error) {
		if err := validateFakeCount(count); err != nil {
			return nil, err
		}
		pol := choosePolicies(policies, fallback)
		out := make([]T, count)
		for i := range count {
			var base T
			v, err := fakeMergeTyped(base, engine, pol)
			if err != nil {
				return nil, err
			}
			if override != nil {
				if err := runFakeOverride("FakeList", func() { override(i, &v) }); err != nil {
					return nil, err
				}
			}
			out[i] = v
		}
		return out, nil
	}}
}

// FakeSlice generates a fresh []T into one field of a cloned base R,
// selected by selectField, leaving the rest of base untouched.
func FakeSlice[R any, T any](base R, selectField func(*R) *[]T, count int, override func(int, *T), policies ...FakePolicy) FakedValue[R] {
	return FakedValue[R]{resultType: reflect.TypeFor[R](), resolve: func(engine StructFaker, fallback []FakePolicy) (R, error) {
		var zero R
		if err := validateFakeCount(count); err != nil {
			return zero, err
		}
		if selectField == nil {
			return zero, errors.New("mock: FakeSlice selectField must not be nil")
		}
		cloned, ok := reflectutil.Clone(base).(R)
		if !ok {
			return zero, errors.New("mock: FakeSlice failed to clone the base value")
		}
		target := selectField(&cloned)
		if target == nil {
			return zero, errors.New("mock: FakeSlice selectField returned a nil field pointer")
		}
		if !sliceFieldBelongsToClone(&cloned, target) {
			return zero, errors.New("mock: FakeSlice selectField must return a slice field belonging to the cloned response")
		}

		pol := choosePolicies(policies, fallback)
		items := make([]T, count)
		for i := range count {
			var elem T
			v, err := fakeMergeTyped(elem, engine, pol)
			if err != nil {
				return zero, err
			}
			if override != nil {
				if err := runFakeOverride("FakeSlice", func() { override(i, &v) }); err != nil {
					return zero, err
				}
			}
			items[i] = v
		}
		*target = items
		return cloned, nil
	}}
}

func validateFakeCount(count int) error {
	if count < 0 {
		return fmt.Errorf("mock: fake list count must not be negative, got %d", count)
	}
	if count > maxFakeListLength {
		return fmt.Errorf("mock: fake list count %d exceeds the safety limit of %d", count, maxFakeListLength)
	}
	return nil
}

// fakeMergeTyped clones base, then applies each policy in order: generate a
// fresh value of the same type, merge its eligible fields into the clone
// (base's non-zero fields always win), and move to the next policy against
// the result so far. No policies means no faker work at all.
func fakeMergeTyped[T any](base T, engine StructFaker, policies []FakePolicy) (T, error) {
	if len(policies) == 0 {
		return base, nil
	}
	eng := engineOrDefault(engine)

	cloned, ok := reflectutil.Clone(base).(T)
	if !ok {
		var zero T
		return zero, errors.New("mock: faker failed to clone the base value")
	}

	rv := reflect.ValueOf(&cloned).Elem()
	if err := validateFakePoliciesForType(rv.Type(), policies); err != nil {
		var zero T
		return zero, err
	}
	if rv.Kind() != reflect.Struct {
		// Faking only ever fills struct fields (a gofi response wrapper
		// and everything nested inside it); a non-struct T has nothing
		// eligible to merge, so it passes through unchanged.
		return cloned, nil
	}

	for _, policy := range policies {
		generated := new(T)
		if err := fillSafely(eng, generated, policy.Options); err != nil {
			var zero T
			return zero, err
		}
		gv := reflect.ValueOf(generated).Elem()
		if err := mergeEligibleFields(rv, gv, policy, ""); err != nil {
			var zero T
			return zero, err
		}
	}
	return cloned, nil
}

// fakeMergeAny is fakeMergeTyped's type-erased twin, used for an ordinary
// (non-FakedValue) reply value when a case/operation/server policy is
// active. It only ever touches struct values, same as fakeMergeTyped.
func fakeMergeAny(value any, engine StructFaker, policies []FakePolicy) (any, error) {
	if len(policies) == 0 || value == nil {
		return value, nil
	}
	eng := engineOrDefault(engine)

	cloned := reflectutil.Clone(value)
	rv := reflect.ValueOf(cloned)
	if err := validateFakePoliciesForType(rv.Type(), policies); err != nil {
		return nil, err
	}
	if rv.Kind() != reflect.Struct {
		return value, nil
	}

	ptr := reflect.New(rv.Type())
	ptr.Elem().Set(rv)

	for _, policy := range policies {
		generated := reflect.New(rv.Type())
		if err := fillSafely(eng, generated.Interface(), policy.Options); err != nil {
			return nil, err
		}
		if err := mergeEligibleFields(ptr.Elem(), generated.Elem(), policy, ""); err != nil {
			return nil, err
		}
	}
	return ptr.Elem().Interface(), nil
}

// fillSafely calls engine.Fill and converts any panic into an error. This
// protects against both the default go-faker adapter and any custom
// engine a caller supplies through FakerConfig.Engine — a bad response
// schema or a misbehaving custom engine must never crash a request.
func fillSafely(engine StructFaker, target any, options FakeOptions) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mock: faker engine panicked generating %T: %v", target, r)
		}
	}()
	if err := engine.Fill(target, options); err != nil {
		return fmt.Errorf("mock: faker generation failed: %w", err)
	}
	return nil
}

func runFakeOverride(name string, fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mock: %s override panicked: %v", name, r)
		}
	}()
	fn()
	return nil
}

var timeType = reflect.TypeOf(time.Time{})
var fakerProviderRegistry sync.Map

type fakeVisitKey struct {
	ptr uintptr
	typ reflect.Type
}

func registerFakeProviders(providers []FakeProvider) error {
	seen := make(map[string]struct{}, len(providers))
	for _, provider := range providers {
		tag := strings.TrimSpace(provider.Tag)
		if tag == "" {
			return errors.New("mock: faker provider tag must not be empty")
		}
		if provider.Provider == nil {
			return fmt.Errorf("mock: faker provider %q must not be nil", tag)
		}
		if _, ok := seen[tag]; ok {
			return fmt.Errorf("mock: faker provider tag %q is declared more than once", tag)
		}
		seen[tag] = struct{}{}

		if _, ok := fakerProviderRegistry.Load(tag); ok {
			return fmt.Errorf("mock: faker provider tag %q is already registered in this process", tag)
		}
		if err := fakerv4.AddProvider(tag, provider.Provider); err != nil {
			return fmt.Errorf("mock: faker provider %q registration failed: %w", tag, err)
		}
		fakerProviderRegistry.Store(tag, struct{}{})
	}
	return nil
}

func validateFakePoliciesForType(root reflect.Type, policies []FakePolicy) error {
	for _, policy := range policies {
		if err := validateFakePolicyForType(root, policy); err != nil {
			return err
		}
	}
	return nil
}

func validateFakePolicyForType(root reflect.Type, policy FakePolicy) error {
	switch policy.Mode {
	case FakeTagged, FakeZeroValues:
	default:
		return fmt.Errorf("mock: unsupported fake mode %q", policy.Mode)
	}

	seenOnly := make(map[string]struct{}, len(policy.Options.Only))
	for _, path := range policy.Options.Only {
		seenOnly[path] = struct{}{}
	}

	for _, path := range policy.Options.Except {
		if _, ok := seenOnly[path]; ok {
			return fmt.Errorf("mock: fake policy path %q cannot appear in both Only and Except", path)
		}
	}

	root = derefType(root)
	if root == nil {
		return nil
	}
	if root.Kind() != reflect.Struct {
		if len(policy.Options.Only) > 0 || len(policy.Options.Except) > 0 {
			return fmt.Errorf("mock: fake policy field paths require a struct response, got %s", root)
		}
		return nil
	}

	for _, path := range policy.Options.Only {
		if err := validateFakeFieldPath(root, path); err != nil {
			return err
		}
	}
	for _, path := range policy.Options.Except {
		if err := validateFakeFieldPath(root, path); err != nil {
			return err
		}
	}
	if err := validateEligibleFieldTypes(root, policy, ""); err != nil {
		return err
	}
	return nil
}

func validateFakeFieldPath(root reflect.Type, path string) error {
	current := root
	parts := strings.Split(path, ".")
	for _, part := range parts {
		current = derefType(current)
		if current == nil || current.Kind() != reflect.Struct {
			return fmt.Errorf("mock: fake field path %q does not resolve on %s", path, root)
		}
		field, ok := current.FieldByName(part)
		if !ok {
			return fmt.Errorf("mock: fake field path %q references unknown field %q on %s", path, part, current)
		}
		if !field.IsExported() {
			return fmt.Errorf("mock: fake field path %q references unexported field %q on %s", path, part, current)
		}
		current = field.Type
	}
	return nil
}

func validateEligibleFieldTypes(root reflect.Type, policy FakePolicy, pathPrefix string) error {
	root = derefType(root)
	if root == nil || root.Kind() != reflect.Struct {
		return nil
	}
	for i := range root.NumField() {
		field := root.Field(i)
		if !field.IsExported() {
			continue
		}
		tag := field.Tag.Get("faker")
		if tag == "-" {
			continue
		}

		path := field.Name
		if pathPrefix != "" {
			path = pathPrefix + "." + field.Name
		}

		fieldType := field.Type
		deref := derefType(fieldType)
		if deref != nil && deref.Kind() == reflect.Struct && deref != timeType {
			if err := validateEligibleFieldTypes(deref, policy, path); err != nil {
				return err
			}
			continue
		}

		if !leafEligible(policy, tag, path) {
			continue
		}
		if err := validateSupportedEligibleType(fieldType, path); err != nil {
			return err
		}
	}
	return nil
}

func validateSupportedEligibleType(t reflect.Type, path string) error {
	t = derefType(t)
	if t == nil {
		return nil
	}

	switch t.Kind() {
	case reflect.Interface:
		return fmt.Errorf("mock: fake field %q uses unsupported interface type %s", path, t)
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return fmt.Errorf("mock: fake field %q uses unsupported type %s", path, t)
	case reflect.Map:
		if err := validateSupportedContainerType(t.Key(), path+"<key>"); err != nil {
			return err
		}
		if err := validateSupportedContainerType(t.Elem(), path+"<value>"); err != nil {
			return err
		}
	case reflect.Slice, reflect.Array:
		if err := validateSupportedContainerType(t.Elem(), path+"[]"); err != nil {
			return err
		}
	}

	return nil
}

func validateSupportedContainerType(t reflect.Type, path string) error {
	t = derefType(t)
	if t == nil {
		return nil
	}
	switch t.Kind() {
	case reflect.Interface:
		return fmt.Errorf("mock: fake field %q uses unsupported interface type %s", path, t)
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return fmt.Errorf("mock: fake field %q uses unsupported type %s", path, t)
	case reflect.Map:
		if err := validateSupportedContainerType(t.Key(), path+"<key>"); err != nil {
			return err
		}
		if err := validateSupportedContainerType(t.Elem(), path+"<value>"); err != nil {
			return err
		}
	case reflect.Slice, reflect.Array:
		if err := validateSupportedContainerType(t.Elem(), path+"[]"); err != nil {
			return err
		}
	}
	return nil
}

func derefType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// mergeEligibleFields walks base and generated (same struct type) field by
// field. Struct-kind fields (other than time.Time, whose fields are
// unexported and must be treated as a leaf) are always recursed into,
// regardless of eligibility, since eligibility is a per-leaf-field
// decision keyed by its full dotted path. Every other kind is a leaf:
// eligible and currently zero on base means "replace with a clone of the
// generated value"; anything else is left alone.
func mergeEligibleFields(base, generated reflect.Value, policy FakePolicy, pathPrefix string) error {
	t := base.Type()
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		tag := field.Tag.Get("faker")
		if tag == "-" {
			continue // absolute skip, always, regardless of mode.
		}

		path := field.Name
		if pathPrefix != "" {
			path = pathPrefix + "." + field.Name
		}

		baseField := base.Field(i)
		genField := generated.Field(i)

		if baseField.Kind() == reflect.Struct && field.Type != timeType {
			if err := mergeEligibleFields(baseField, genField, policy, path); err != nil {
				return err
			}
			continue
		}

		if baseField.Kind() == reflect.Pointer && field.Type.Elem().Kind() == reflect.Struct && field.Type.Elem() != timeType {
			if baseField.IsNil() {
				if genField.IsNil() {
					continue
				}
				if !structHasEligibleLeaves(genField.Elem().Type(), policy, path) {
					continue
				}
				baseField.Set(reflect.New(field.Type.Elem()))
			}
			if genField.IsNil() {
				continue
			}
			if err := mergeEligibleFields(baseField.Elem(), genField.Elem(), policy, path); err != nil {
				return err
			}
			continue
		}

		if !leafEligible(policy, tag, path) {
			continue
		}
		if !baseField.IsZero() {
			continue // explicit non-zero value always wins.
		}
		if !baseField.CanSet() {
			continue
		}
		baseField.Set(reflect.ValueOf(reflectutil.Clone(genField.Interface())))
	}
	return nil
}

func structHasEligibleLeaves(t reflect.Type, policy FakePolicy, pathPrefix string) bool {
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		tag := field.Tag.Get("faker")
		if tag == "-" {
			continue
		}

		path := field.Name
		if pathPrefix != "" {
			path = pathPrefix + "." + field.Name
		}

		fieldType := derefType(field.Type)
		if fieldType != nil && fieldType.Kind() == reflect.Struct && fieldType != timeType {
			if structHasEligibleLeaves(fieldType, policy, path) {
				return true
			}
			continue
		}

		if leafEligible(policy, tag, path) {
			return true
		}
	}
	return false
}

func sliceFieldBelongsToClone(owner any, target any) bool {
	root := reflect.ValueOf(owner)
	if !root.IsValid() || root.Kind() != reflect.Pointer || root.IsNil() {
		return false
	}
	targetValue := reflect.ValueOf(target)
	if !targetValue.IsValid() || targetValue.Kind() != reflect.Pointer || targetValue.IsNil() {
		return false
	}
	return findSliceFieldPointer(root.Elem(), targetValue.Pointer(), make(map[fakeVisitKey]struct{}))
}

func findSliceFieldPointer(v reflect.Value, target uintptr, visited map[fakeVisitKey]struct{}) bool {
	v = reflect.Indirect(v)
	if !v.IsValid() {
		return false
	}

	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			field := v.Field(i)
			if !field.CanAddr() {
				continue
			}
			if field.Kind() == reflect.Slice && field.Addr().Pointer() == target {
				return true
			}
			if descendIntoField(field) && findSliceFieldPointer(field, target, visited) {
				return true
			}
		}
	case reflect.Pointer:
		if v.IsNil() {
			return false
		}
		key := fakeVisitKey{ptr: v.Pointer(), typ: v.Type()}
		if _, ok := visited[key]; ok {
			return false
		}
		visited[key] = struct{}{}
		return findSliceFieldPointer(v.Elem(), target, visited)
	}

	return false
}

func descendIntoField(v reflect.Value) bool {
	v = reflect.Indirect(v)
	if !v.IsValid() {
		return false
	}
	return v.Kind() == reflect.Struct && v.Type() != timeType
}

func leafEligible(policy FakePolicy, tag string, path string) bool {
	modeEligible := policy.Mode == FakeZeroValues || (policy.Mode == FakeTagged && tag != "")
	if !modeEligible {
		return false
	}
	if len(policy.Options.Only) > 0 && !containsPath(policy.Options.Only, path) {
		return false
	}
	if containsPath(policy.Options.Except, path) {
		return false
	}
	return true
}

func containsPath(paths []string, path string) bool {
	for _, p := range paths {
		if p == path {
			return true
		}
	}
	return false
}
