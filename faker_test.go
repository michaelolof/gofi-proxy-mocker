package mock

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/michaelolof/gofi"
)

func reqTestOpts(path string) gofi.TestOptions {
	return gofi.TestOptions{Method: http.MethodGet, Path: path}
}

func containsAll(s string, substrs ...string) bool {
	for _, sub := range substrs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}

type fakerTestAddress struct {
	City string `faker:"word"`
}

type fakerTestUser struct {
	ID        string             `json:"id" faker:"uuid_hyphenated"`
	Email     string             `json:"email" faker:"email"`
	Age       int                `json:"age" faker:"oneof: 18, 25, 40"`
	Status    string             `json:"status" faker:"-"`
	Untagged  string             `json:"untagged"`
	Tags      []string           `json:"tags"`
	Meta      map[string]string  `json:"meta"`
	Address   *fakerTestAddress  `json:"address"`
	CreatedAt time.Time          `json:"created_at"`
	Profile   fakerTestNestedFoo `json:"profile"`
}

type fakerTestNestedFoo struct {
	Plan string `json:"plan" faker:"oneof: starter, pro"`
}

type fakerProviderTestValue struct {
	Code string `json:"code" faker:"faker_test_custom_code"`
}

type fakerProviderSchema struct {
	Ok struct {
		Body fakerProviderTestValue `json:"body"`
	}
}

type fakerAliasID string

type fakerArrayAndAlias struct {
	IDs   [2]fakerAliasID `faker:"-"`
	Code  fakerAliasID    `faker:"uuid_hyphenated"`
	Stamp time.Time       `faker:"-"`
}

func TestFaker_TaggedFieldsOnlyTouchesTaggedZeroFields(t *testing.T) {
	base := fakerTestUser{Status: "active", Untagged: "keep-me"}
	out, err := fakeMergeTyped(base, nil, []FakePolicy{TaggedFields()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.ID == "" || out.Email == "" {
		t.Fatalf("want tagged zero fields filled, got %+v", out)
	}
	if out.Status != "active" {
		t.Fatalf("faker:\"-\" field must never change, got %q", out.Status)
	}
	if out.Untagged != "keep-me" {
		t.Fatalf("untagged fields must never change in tagged mode, got %q", out.Untagged)
	}
	if out.Tags != nil || out.Meta != nil {
		t.Fatalf("untagged nil fields must stay nil in tagged mode, got %+v", out)
	}
	if out.Address == nil || out.Address.City == "" {
		t.Fatalf("tagged descendants behind a nil pointer must be generated, got %+v", out.Address)
	}
	if out.Profile.Plan == "" {
		t.Fatalf("tagged fields inside a nested struct must still be filled, got %+v", out.Profile)
	}
}

func TestFaker_ExplicitNonZeroTaggedFieldIsPreserved(t *testing.T) {
	base := fakerTestUser{Email: "fixed@example.com"}
	out, err := fakeMergeTyped(base, nil, []FakePolicy{TaggedFields()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Email != "fixed@example.com" {
		t.Fatalf("explicit non-zero tagged field must win, got %q", out.Email)
	}
}

func TestFaker_ZeroValuesFillsEveryEligibleZeroField(t *testing.T) {
	base := fakerTestUser{Untagged: "explicit"}
	out, err := fakeMergeTyped(base, nil, []FakePolicy{ZeroValues()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.ID == "" || out.Untagged != "explicit" {
		t.Fatalf("got %+v", out)
	}
	if out.Status != "" {
		t.Fatalf("faker:\"-\" must stay skipped even in zero-values mode, got %q", out.Status)
	}
	if out.Tags == nil || out.Meta == nil || out.Address == nil {
		t.Fatalf("zero-values mode must fill nil slice/map/pointer fields, got %+v", out)
	}
}

func TestFaker_ZeroValuesPreservesExplicitMapSliceAndPointerValues(t *testing.T) {
	addr := &fakerTestAddress{City: "lagos"}
	base := fakerTestUser{
		Tags:    []string{"keep"},
		Meta:    map[string]string{"k": "v"},
		Address: addr,
	}
	out, err := fakeMergeTyped(base, nil, []FakePolicy{ZeroValues()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Tags) != 1 || out.Tags[0] != "keep" {
		t.Fatalf("explicit slice value must win, got %+v", out.Tags)
	}
	if out.Meta["k"] != "v" {
		t.Fatalf("explicit map value must win, got %+v", out.Meta)
	}
	if out.Address == nil || out.Address.City != "lagos" {
		t.Fatalf("explicit pointer child must win, got %+v", out.Address)
	}
}

func TestFaker_TaggedFieldsSupportCustomAliasTypes(t *testing.T) {
	out, err := fakeMergeTyped(fakerArrayAndAlias{}, nil, []FakePolicy{TaggedFields()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Code == "" {
		t.Fatalf("want tagged alias field filled, got %+v", out)
	}
}

func TestFaker_ZeroValuesLeavesExplicitTimeValuesUntouched(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	out, err := fakeMergeTyped(fakerArrayAndAlias{Stamp: now}, nil, []FakePolicy{ZeroValues()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Stamp.Equal(now) {
		t.Fatalf("explicit time value must win, got %v want %v", out.Stamp, now)
	}
}

func TestFaker_ZeroValuesSupportArrayFields(t *testing.T) {
	type arrayWrapper struct {
		Codes [2]string
	}
	out, err := fakeMergeTyped(arrayWrapper{}, nil, []FakePolicy{ZeroValues()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Codes[0] == "" || out.Codes[1] == "" {
		t.Fatalf("want array elements filled, got %+v", out.Codes)
	}
}

func TestFaker_OnlyRestrictsEligibleFields(t *testing.T) {
	base := fakerTestUser{}
	out, err := fakeMergeTyped(base, nil, []FakePolicy{ZeroValues(Only("Email"))})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Email == "" {
		t.Fatal("want Email filled (in Only list)")
	}
	if out.ID != "" || out.Untagged != "" {
		t.Fatalf("want everything outside Only left zero, got %+v", out)
	}
}

func TestFaker_ExceptRemovesFieldsFromEligibleSet(t *testing.T) {
	base := fakerTestUser{}
	out, err := fakeMergeTyped(base, nil, []FakePolicy{ZeroValues(Except("Email"))})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Email != "" {
		t.Fatalf("want Email excluded and left zero, got %q", out.Email)
	}
	if out.ID == "" {
		t.Fatal("want everything else still filled")
	}
}

func TestFaker_NestedFieldOnlyPathUsesDotNotation(t *testing.T) {
	base := fakerTestUser{}
	out, err := fakeMergeTyped(base, nil, []FakePolicy{ZeroValues(Only("Profile.Plan"))})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Profile.Plan == "" {
		t.Fatal("want Profile.Plan filled")
	}
	if out.ID != "" {
		t.Fatalf("want everything outside Only left zero, got %+v", out)
	}
}

func TestFaker_ZeroValuesRecursesIntoNonNilPointerChildren(t *testing.T) {
	base := fakerTestUser{Address: &fakerTestAddress{}}
	out, err := fakeMergeTyped(base, nil, []FakePolicy{ZeroValues()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Address == nil || out.Address.City == "" {
		t.Fatalf("want nested pointer child fields filled, got %+v", out.Address)
	}
}

func TestFaker_FakedWithOverridesIntentionalZeroValues(t *testing.T) {
	type fakedWithSchema struct {
		Active bool    `faker:"-"`
		Score  int     `faker:"-"`
		Name   string  `faker:"-"`
		Ptr    *string `faker:"-"`
	}
	fv := FakedWith(func(v *fakedWithSchema) {
		v.Active = false
		v.Score = 0
		v.Name = ""
		v.Ptr = nil
	}, ZeroValues())

	resolved, err := fv.resolveFaked(nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	v := resolved.(fakedWithSchema)
	if v.Active != false || v.Score != 0 || v.Name != "" || v.Ptr != nil {
		t.Fatalf("FakedWith must be able to assign real zero values after generation, got %+v", v)
	}
}

func TestFaker_FakedWithPanicBecomesError(t *testing.T) {
	fv := FakedWith(func(*fakerTestUser) {
		panic("boom")
	}, TaggedFields())

	if _, err := fv.resolveFaked(nil, nil); err == nil || !strings.Contains(err.Error(), "FakedWith") {
		t.Fatalf("want FakedWith panic returned as an error, got %v", err)
	}
}

func TestFaker_FakeListGeneratesIndependentElementsWithIndexedOverride(t *testing.T) {
	fv := FakeList(3, func(i int, u *fakerTestUser) {
		if i == 0 {
			u.Untagged = "first"
		}
	}, TaggedFields())

	resolved, err := fv.resolveFaked(nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	list := resolved.([]fakerTestUser)
	if len(list) != 3 {
		t.Fatalf("want 3 elements, got %d", len(list))
	}
	if list[0].Untagged != "first" {
		t.Fatalf("index-0 override did not apply: %+v", list[0])
	}
	if list[0].ID == list[1].ID || list[1].ID == list[2].ID {
		t.Fatalf("elements must be generated independently, got %+v", list)
	}
}

type fakeSliceWrapper struct {
	Body struct {
		Users []fakerTestUser
	}
}

func TestFaker_FakeSlicePopulatesSelectedFieldAndPreservesRestOfBase(t *testing.T) {
	base := fakeSliceWrapper{}
	fv := FakeSlice(base, func(w *fakeSliceWrapper) *[]fakerTestUser { return &w.Body.Users }, 2,
		func(i int, u *fakerTestUser) { u.Untagged = "elem" }, TaggedFields())

	resolved, err := fv.resolveFaked(nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w := resolved.(fakeSliceWrapper)
	if len(w.Body.Users) != 2 {
		t.Fatalf("want 2 users, got %d", len(w.Body.Users))
	}
	if w.Body.Users[0].Untagged != "elem" || w.Body.Users[1].Untagged != "elem" {
		t.Fatalf("override did not apply to all elements: %+v", w.Body.Users)
	}
}

func TestFaker_FakeSliceRejectsNilSelectorResult(t *testing.T) {
	base := fakeSliceWrapper{}
	fv := FakeSlice(base, func(w *fakeSliceWrapper) *[]fakerTestUser { return nil }, 1, nil)
	if _, err := fv.resolveFaked(nil, nil); err == nil {
		t.Fatal("want an error for a nil selector result")
	}
}

func TestFaker_FakeSliceRejectsSelectorOutsideClonedResponse(t *testing.T) {
	base := fakeSliceWrapper{}
	external := []fakerTestUser{}
	fv := FakeSlice(base, func(*fakeSliceWrapper) *[]fakerTestUser { return &external }, 1, nil)
	if _, err := fv.resolveFaked(nil, nil); err == nil || !strings.Contains(err.Error(), "belonging to the cloned response") {
		t.Fatalf("want selector-ownership error, got %v", err)
	}
}

func TestFaker_FakeListOverridePanicBecomesError(t *testing.T) {
	fv := FakeList(1, func(int, *fakerTestUser) {
		panic("boom")
	}, TaggedFields())
	if _, err := fv.resolveFaked(nil, nil); err == nil || !strings.Contains(err.Error(), "FakeList") {
		t.Fatalf("want FakeList panic returned as an error, got %v", err)
	}
}

func TestFaker_FakeSliceOverridePanicBecomesError(t *testing.T) {
	base := fakeSliceWrapper{}
	fv := FakeSlice(base, func(w *fakeSliceWrapper) *[]fakerTestUser { return &w.Body.Users }, 1,
		func(int, *fakerTestUser) { panic("boom") }, TaggedFields())
	if _, err := fv.resolveFaked(nil, nil); err == nil || !strings.Contains(err.Error(), "FakeSlice") {
		t.Fatalf("want FakeSlice panic returned as an error, got %v", err)
	}
}

func TestFaker_FakeListNegativeCountRejected(t *testing.T) {
	fv := FakeList(-1, func(int, *fakerTestUser) {})
	if _, err := fv.resolveFaked(nil, nil); err == nil {
		t.Fatal("want an error for a negative count")
	}
}

func TestFaker_FakeListExcessiveCountRejected(t *testing.T) {
	fv := FakeList(maxFakeListLength+1, func(int, *fakerTestUser) {})
	if _, err := fv.resolveFaked(nil, nil); err == nil {
		t.Fatal("want an error for a count over the safety limit")
	}
}

func TestFaker_PerRequestFreshnessAndImmutableBaseFixture(t *testing.T) {
	base := fakerTestUser{}
	first, err := fakeMergeTyped(base, nil, []FakePolicy{TaggedFields()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	second, err := fakeMergeTyped(base, nil, []FakePolicy{TaggedFields()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if first.ID == second.ID {
		t.Fatal("want a fresh value generated each call, got the same ID twice")
	}
	if base.ID != "" {
		t.Fatalf("the base fixture must never be mutated, got %+v", base)
	}
}

func TestFaker_NoPolicyIsANoOp(t *testing.T) {
	base := fakerTestUser{}
	out, err := fakeMergeTyped(base, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.ID != "" {
		t.Fatalf("no policy must mean no faker work at all, got %+v", out)
	}
}

func TestFaker_ChoosePolicies_ExplicitOverridesFallback(t *testing.T) {
	explicit := []FakePolicy{TaggedFields()}
	fallback := []FakePolicy{ZeroValues()}
	got := choosePolicies(explicit, fallback)
	if len(got) != 1 || got[0].Mode != FakeTagged {
		t.Fatalf("want explicit to win, got %+v", got)
	}
	got = choosePolicies(nil, fallback)
	if len(got) != 1 || got[0].Mode != FakeZeroValues {
		t.Fatalf("want fallback used when explicit is empty, got %+v", got)
	}
}

func TestFaker_ValidatePolicyRejectsUnknownPath(t *testing.T) {
	err := validateFakePoliciesForType(reflect.TypeFor[fakerPipelineOK](), []FakePolicy{ZeroValues(Only("Missing"))})
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("want unknown path validation error, got %v", err)
	}
}

func TestFaker_ValidatePolicyRejectsOnlyExceptConflict(t *testing.T) {
	err := validateFakePoliciesForType(reflect.TypeFor[fakerPipelineOK](), []FakePolicy{ZeroValues(Only("Body"), Except("Body"))})
	if err == nil || !strings.Contains(err.Error(), "both Only and Except") {
		t.Fatalf("want Only/Except conflict error, got %v", err)
	}
}

type panicEngine struct{}

func (panicEngine) Fill(target any, _ FakeOptions) error {
	panic("boom")
}

func TestFaker_EnginePanicBecomesAnErrorNotACrash(t *testing.T) {
	base := fakerTestUser{}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("faker must convert an engine panic into an error, got a panic: %v", r)
		}
	}()
	_, err := fakeMergeTyped(base, panicEngine{}, []FakePolicy{TaggedFields()})
	if err == nil {
		t.Fatal("want an error when the engine panics")
	}
}

type errEngine struct{}

func (errEngine) Fill(target any, _ FakeOptions) error {
	return errors.New("engine refused")
}

func TestFaker_EngineErrorPropagates(t *testing.T) {
	base := fakerTestUser{}
	_, err := fakeMergeTyped(base, errEngine{}, []FakePolicy{TaggedFields()})
	if err == nil {
		t.Fatal("want the engine's error to propagate")
	}
}

func TestFaker_UnsupportedInterfaceFieldReturnsErrorNotPanic(t *testing.T) {
	type unsupported struct {
		Payload any `faker:"word"`
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("want error, got panic %v", r)
		}
	}()
	_, err := fakeMergeTyped(unsupported{}, nil, []FakePolicy{TaggedFields()})
	if err == nil {
		t.Fatal("want unsupported interface field to return an error")
	}
}

func TestFaker_UnsupportedMapShapeReturnsErrorNotPanic(t *testing.T) {
	type unsupported struct {
		Meta map[string]any
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("want error, got panic %v", r)
		}
	}()
	_, err := fakeMergeTyped(unsupported{}, nil, []FakePolicy{ZeroValues()})
	if err == nil {
		t.Fatal("want unsupported map shape to return an error")
	}
}

func TestFaker_CustomProviderRegistersAtStartupAndGeneratesValues(t *testing.T) {
	_, err := New(Config{
		Faker: FakerConfig{
			Enabled: true,
			Mode:    FakeTagged,
			Providers: []FakeProvider{{
				Tag: "faker_test_custom_code",
				Provider: func(v reflect.Value) (any, error) {
					return "CUSTOM-OK", nil
				},
			}},
		},
	}, Route("/x", GET(gofiTestSchema{}, replyFrom("ok"))))
	if err != nil {
		t.Fatalf("unexpected New error: %v", err)
	}

	out, err := fakeMergeTyped(fakerProviderSchema{}.Ok, nil, []FakePolicy{TaggedFields()})
	if err != nil {
		t.Fatalf("unexpected faker error: %v", err)
	}
	if out.Body.Code != "CUSTOM-OK" {
		t.Fatalf("want startup-registered custom provider to run, got %+v", out)
	}
}

func TestFaker_CustomProviderConflictRejectedAtStartup(t *testing.T) {
	tag := "faker_test_conflict_code"
	first, err := New(Config{
		Faker: FakerConfig{
			Providers: []FakeProvider{{
				Tag: tag,
				Provider: func(v reflect.Value) (any, error) {
					return "ONE", nil
				},
			}},
		},
	}, Route("/x", GET(gofiTestSchema{}, replyFrom("one"))))
	if err != nil {
		t.Fatalf("unexpected first New error: %v", err)
	}
	if first == nil {
		t.Fatal("want first server created")
	}

	_, err = New(Config{
		Faker: FakerConfig{
			Providers: []FakeProvider{{
				Tag: tag,
				Provider: func(v reflect.Value) (any, error) {
					return "TWO", nil
				},
			}},
		},
	}, Route("/x", GET(gofiTestSchema{}, replyFrom("two"))))
	if err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("want provider conflict error, got %v", err)
	}
}

func TestFaker_CustomProviderDuplicateInSingleConfigRejected(t *testing.T) {
	_, err := New(Config{
		Faker: FakerConfig{
			Providers: []FakeProvider{
				{
					Tag: "faker_test_duplicate_code",
					Provider: func(v reflect.Value) (any, error) {
						return "ONE", nil
					},
				},
				{
					Tag: "faker_test_duplicate_code",
					Provider: func(v reflect.Value) (any, error) {
						return "TWO", nil
					},
				},
			},
		},
	}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))
	if err == nil || !strings.Contains(err.Error(), "declared more than once") {
		t.Fatalf("want duplicate-provider error, got %v", err)
	}
}

func TestFaker_ConcurrentGenerationDefaultAndCustomEngineIsRaceFree(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			base := fakerTestUser{}
			var engine StructFaker
			if i%2 == 0 {
				engine = fixedValueEngine{}
			}
			if _, err := fakeMergeTyped(base, engine, []FakePolicy{TaggedFields()}); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
}

type fixedValueEngine struct{}

func (fixedValueEngine) Fill(target any, _ FakeOptions) error {
	if u, ok := target.(*fakerTestUser); ok {
		u.ID = "fixed-id"
		u.Email = "fixed@example.com"
		u.Age = 30
		u.Profile.Plan = "pro"
	}
	return nil
}

// --- Pipeline integration ---

type fakerPipelineOK struct {
	Body fakerTestUser
}

type fakerPipelineSchema struct {
	Request struct {
		Path struct {
			ID string
		}
	}
	Ok fakerPipelineOK
}

func TestFaker_Pipeline_OperationPolicyAppliesToPlainReplyValue(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(fakerPipelineSchema{}, func(m *Method[fakerPipelineSchema]) {
		m.Fake(TaggedFields())
		m.Default().Reply(http.StatusOK, fakerPipelineOK{Body: fakerTestUser{Status: "active"}})
	})))

	resp, err := s.router.Test(reqTestOpts("/x"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got %d: %s", resp.StatusCode, resp.Body)
	}
	if !containsAll(string(resp.Body), `"status":"active"`) {
		t.Fatalf("explicit field must survive faking, got %s", resp.Body)
	}
	if containsAll(string(resp.Body), `"id":""`) {
		t.Fatalf("want the tagged id field filled, got %s", resp.Body)
	}
}

func TestFaker_Pipeline_CasePolicyOverridesOperationPolicy(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(fakerPipelineSchema{}, func(m *Method[fakerPipelineSchema]) {
		// Operation default is TaggedFields: Untagged would stay empty.
		// Case policy is ZeroValues: Untagged (zero, untagged) would be
		// filled instead. Whichever one actually ran is visible in
		// Untagged, since it behaves differently between the two modes.
		m.Fake(TaggedFields())
		m.Default().Fake(ZeroValues()).Reply(http.StatusOK, fakerPipelineOK{Body: fakerTestUser{}})
	})))

	resp, err := s.router.Test(reqTestOpts("/x"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if containsAll(string(resp.Body), `"untagged":""`) {
		t.Fatalf("case policy (ZeroValues) must win over operation policy (TaggedFields); want untagged filled, got %s", resp.Body)
	}
}

func TestFaker_Pipeline_ServerDefaultOnlyAppliesWithNoCaseOrOperationPolicy(t *testing.T) {
	s := newTestServer(t, Config{
		Faker: FakerConfig{Enabled: true, Mode: FakeTagged},
	}, Route("/x", GET(fakerPipelineSchema{}, func(m *Method[fakerPipelineSchema]) {
		m.Default().Reply(http.StatusOK, fakerPipelineOK{Body: fakerTestUser{Status: "active"}})
	})))

	resp, err := s.router.Test(reqTestOpts("/x"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if containsAll(string(resp.Body), `"id":""`) {
		t.Fatalf("want the server default policy to fill tagged fields, got %s", resp.Body)
	}
}

func TestFaker_Pipeline_StaticReplyUnknownPathRejectedAtStartup(t *testing.T) {
	_, err := New(Config{}, Route("/x", GET(fakerPipelineSchema{}, func(m *Method[fakerPipelineSchema]) {
		m.Fake(ZeroValues(Only("Missing")))
		m.Default().Reply(http.StatusOK, fakerPipelineOK{Body: fakerTestUser{}})
	})))
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("want startup validation error, got %v", err)
	}
}

func TestFaker_Pipeline_DynamicReplyUnknownPathFailsAtRequestTime(t *testing.T) {
	var got *RuntimeError
	s := newTestServer(t, Config{
		Hooks: Hooks{
			Error: func(err *RuntimeError) { got = err },
		},
	}, Route("/x", GET(fakerPipelineSchema{}, func(m *Method[fakerPipelineSchema]) {
		m.Fake(ZeroValues(Only("Missing")))
		m.Default().ReplyFunc(http.StatusOK, func(*fakerPipelineSchema) (any, error) {
			return fakerPipelineOK{Body: fakerTestUser{}}, nil
		})
	})))

	resp, err := s.router.Test(reqTestOpts("/x"))
	if err != nil {
		t.Fatalf("unexpected transport error: %v", err)
	}
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(resp.Body), "internal mock error") {
		t.Fatalf("want stable redacted runtime 500, got %d: %s", resp.StatusCode, resp.Body)
	}
	if got == nil || !strings.Contains(got.Error(), "unknown field") {
		t.Fatalf("want runtime hook to retain the unknown field cause, got %v", got)
	}
}

func TestFaker_Pipeline_DisabledServerAndNoPolicyMeansNoFakerWork(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(fakerPipelineSchema{}, func(m *Method[fakerPipelineSchema]) {
		m.Default().Reply(http.StatusOK, fakerPipelineOK{Body: fakerTestUser{}})
	})))

	resp, err := s.router.Test(reqTestOpts("/x"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !containsAll(string(resp.Body), `"id":""`) {
		t.Fatalf("want no faker work with no policy anywhere, got %s", resp.Body)
	}
}

func TestFaker_Pipeline_ExplicitFakedWrapperWinsOverCasePolicy(t *testing.T) {
	// The matched case's fallback policy is ZeroValues (would also fill
	// Untagged), but the reply value wraps itself in Faked(..., TaggedFields())
	// explicitly — the wrapper's own policy must win, per precedence rule 1.
	rt := &serverRuntime{}
	result := resolvedCase{
		response:      ResponseValue{Status: http.StatusOK, Value: Faked(fakerTestUser{Status: "active"}, TaggedFields())},
		fakerPolicies: []FakePolicy{ZeroValues()},
	}
	if err := rt.applyFaker(&result); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := result.response.Value.(fakerTestUser)
	if body.ID == "" {
		t.Fatal("want the tagged field filled by the wrapper's own policy")
	}
	if body.Untagged != "" {
		t.Fatalf("want ZeroValues (the case fallback policy) NOT applied since the wrapper had its own policy, got %+v", body)
	}
	if body.Status != "active" {
		t.Fatalf("explicit value must survive, got %q", body.Status)
	}
}
