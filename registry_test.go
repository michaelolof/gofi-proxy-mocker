package mock

import (
	"net/http"
	"strings"
	"sync"
	"testing"
)

type regTestSchema struct {
	Request struct {
		Path struct {
			ID string
		}
		Header struct {
			Plan string
		}
	}
}

func TestRegistry_DuplicateOperationDetection(t *testing.T) {
	usersA := Route("/users/:id", GET(regTestSchema{}, okReply))
	usersB := Route("/users/:id", GET(regTestSchema{}, okReply)) // separate domain value, same method+path

	r := newRegistry()
	r.add(usersA, usersB)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil || !strings.Contains(err.Error(), "duplicate registration") {
		t.Fatalf("want a duplicate-registration error, got %v", err)
	}
}

func TestRegistry_NoCasesIsInvalid(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		// no Case/Default at all
	}))
	r := newRegistry()
	r.add(rt)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil || !strings.Contains(err.Error(), "no cases") {
		t.Fatalf("want a no-cases error, got %v", err)
	}
}

func TestRegistry_DuplicateCaseNamesRejected(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Case("dup").When(func(s *regTestSchema) bool { return true }).Reply(http.StatusOK, struct{}{})
		m.Case("dup").When(func(s *regTestSchema) bool { return false }).Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil || !strings.Contains(err.Error(), "duplicate case name") {
		t.Fatalf("want a duplicate-case-name error, got %v", err)
	}
}

func TestRegistry_MultipleDefaultsRejected(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Reply(http.StatusOK, struct{}{})
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil || !strings.Contains(err.Error(), "only one Default") {
		t.Fatalf("want a multiple-defaults error, got %v", err)
	}
}

func TestRegistry_DefaultNotLastRejected(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Reply(http.StatusOK, struct{}{})
		m.Case("late").When(func(s *regTestSchema) bool { return true }).Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("want an unreachable-case error, got %v", err)
	}
}

func TestRegistry_UnconditionalNonDefaultCaseMakesLaterCasesUnreachable(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Case("catches everything").Reply(http.StatusOK, struct{}{}) // no When() => unconditional
		m.Case("never reached").When(func(s *regTestSchema) bool { return true }).Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("want an unreachable-case error, got %v", err)
	}
}

func TestRegistry_MissingReplyRejected(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Case("no reply").When(func(s *regTestSchema) bool { return true })
	}))
	r := newRegistry()
	r.add(rt)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil || !strings.Contains(err.Error(), "no Reply") {
		t.Fatalf("want a missing-reply error, got %v", err)
	}
}

func TestRegistry_ValidSingleDefaultCompiles(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	ops := compileOne(t, rt)
	if len(ops) != 1 || len(ops[0].cases) != 1 {
		t.Fatalf("got %+v", ops)
	}
}

func TestRegistry_ConfigureCallbackRunsExactlyOnce(t *testing.T) {
	calls := 0
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		calls++
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	compileOne(t, rt)
	if calls != 1 {
		t.Fatalf("want configure called once, got %d", calls)
	}
}

func TestRegistry_BuilderMutationAfterFreezeDoesNotAffectFrozenOutput(t *testing.T) {
	tags := []string{"a", "b"}
	headers := http.Header{"X-Mock": []string{"1"}}

	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Tags(tags...).Headers(headers).Reply(http.StatusOK, struct{}{})
	}))
	ops := compileOne(t, rt)

	// Mutate the original slices/maps the caller passed in.
	tags[0] = "mutated"
	headers.Set("X-Mock", "mutated")

	if ops[0].cases[0].tags[0] != "a" {
		t.Fatalf("frozen tags were mutated: %v", ops[0].cases[0].tags)
	}
	if ops[0].cases[0].headers.Get("X-Mock") != "1" {
		t.Fatalf("frozen headers were mutated: %v", ops[0].cases[0].headers)
	}
}

func TestRegistry_JoinedErrorIncludesEveryIndependentProblem(t *testing.T) {
	noCases := Route("/y", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		// no cases at all
	}))
	dupA := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	dupB := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Reply(http.StatusOK, struct{}{})
	})) // duplicate of /x GET, both individually valid

	r := newRegistry()
	r.add(noCases, dupA, dupB)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "no cases") || !strings.Contains(msg, "duplicate registration") {
		t.Fatalf("expected both problems in joined error, got: %s", msg)
	}
}

func TestRegistry_OperationIDUniqueness(t *testing.T) {
	one := Route("/one", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Info(Operation{ID: "dup"})
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	two := Route("/two", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Info(Operation{ID: "dup"})
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(one, two)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil || !strings.Contains(err.Error(), `operation id "dup"`) {
		t.Fatalf("want an operation id conflict error, got %v", err)
	}
}

func TestRegistry_Focus_OperationTagKeepsWholeOperation(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Info(Operation{Tags: []string{"checkout"}})
		m.Case("a").When(func(s *regTestSchema) bool { return true }).Reply(http.StatusOK, struct{}{})
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	ops, _, err := r.freeze(freezeOptions{focus: []string{"checkout"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ops) != 1 || len(ops[0].cases) != 2 {
		t.Fatalf("want the whole operation kept, got %+v", ops)
	}
}

func TestRegistry_Focus_CaseTagKeepsOnlyMatchingCasesPlusDefault(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Case("declined").Tags("checkout").When(func(s *regTestSchema) bool { return true }).Reply(http.StatusOK, struct{}{})
		m.Case("other").When(func(s *regTestSchema) bool { return true }).Reply(http.StatusOK, struct{}{})
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	ops, _, err := r.freeze(freezeOptions{focus: []string{"checkout"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ops) != 1 || len(ops[0].cases) != 2 {
		t.Fatalf("want [declined, default] kept, got %+v", ops[0].cases)
	}
	if ops[0].cases[0].name != "declined" || !ops[0].cases[1].isDefault {
		t.Fatalf("want declined then default, got %+v", ops[0].cases)
	}
}

func TestRegistry_Focus_OperationWithNoMatchIsDroppedEntirely(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	ops, _, err := r.freeze(freezeOptions{focus: []string{"nothing-matches"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ops) != 0 {
		t.Fatalf("want the operation dropped, got %+v", ops)
	}
}

func TestRegistry_Focus_ProductionRejectsNonEmptyFocus(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	_, _, err := r.freeze(freezeOptions{focus: []string{"x"}, production: true})
	if err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("want a production-rejects-focus error, got %v", err)
	}
}

func TestRegistry_Focus_WarnsWhenActive(t *testing.T) {
	var warned []string
	prev := FocusWarning
	FocusWarning = func(focus []string) { warned = append(warned, focus...) }
	defer func() { FocusWarning = prev }()

	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	r := newRegistry()
	r.add(rt)
	if _, _, err := r.freeze(freezeOptions{focus: []string{"only-me"}}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warned) != 1 || warned[0] != "only-me" {
		t.Fatalf("want FocusWarning called with [only-me], got %v", warned)
	}
}

// TestRegistry_RealisticRouteGraph is WS-02's completion-gate scenario: a
// users/orders/payments-shaped graph across two path declarations per
// domain, freezing into five distinct operations with no duplicate
// registration and no panic.
func TestRegistry_RealisticRouteGraph(t *testing.T) {
	users := Group("/users",
		Route("",
			GET(regTestSchema{}, func(m *Method[regTestSchema]) {
				m.Info(Operation{ID: "listUsers", Tags: []string{"users"}})
				m.Default().Reply(http.StatusOK, struct{}{})
			}),
			POST(regTestSchema{}, func(m *Method[regTestSchema]) {
				m.Info(Operation{ID: "createUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusCreated, struct{}{})
			}),
		),
		Route("/:id",
			GET(regTestSchema{}, func(m *Method[regTestSchema]) {
				m.Info(Operation{ID: "getUser", Tags: []string{"users"}})
				m.Case("missing").When(func(s *regTestSchema) bool { return s.Request.Path.ID == "missing" }).
					Reply(http.StatusNotFound, struct{}{})
				m.Default().Reply(http.StatusOK, struct{}{})
			}),
			PATCH(regTestSchema{}, func(m *Method[regTestSchema]) {
				m.Info(Operation{ID: "updateUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusOK, struct{}{})
			}),
		),
	)

	payments := Group("/payments",
		Route("/:id",
			POST(regTestSchema{}, func(m *Method[regTestSchema]) {
				m.Info(Operation{ID: "createPayment", Tags: []string{"payments"}})
				m.Case("declined").Tags("checkout").
					When(func(s *regTestSchema) bool { return s.Request.Header.Plan == "declined" }).
					Reply(http.StatusPaymentRequired, struct{}{})
			}),
		),
	)

	r := newRegistry()
	r.add(users, payments)
	ops, _, err := r.freeze(freezeOptions{})
	if err != nil {
		t.Fatalf("unexpected error building a valid realistic graph: %v", err)
	}
	if len(ops) != 5 {
		t.Fatalf("want 5 operations from 2 domains, got %d: %+v", len(ops), ops)
	}
}

func TestRegistry_InvalidGraphNeverPanicsAndReturnsAccumulatedErrors(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("registry must not panic on an invalid graph, got: %v", r)
		}
	}()

	broken := Group("/x",
		Route("", GET(regTestSchema{}, func(m *Method[regTestSchema]) {})), // no cases
		Route("", POST(regTestSchema{}, func(m *Method[regTestSchema]) {
			m.Default().Reply(http.StatusOK, struct{}{})
			m.Default().Reply(http.StatusOK, struct{}{}) // multiple defaults
		})),
	)
	r := newRegistry()
	r.add(broken)
	_, _, err := r.freeze(freezeOptions{})
	if err == nil {
		t.Fatal("expected accumulated errors")
	}
}

func TestRegistry_FrozenOutputSafeUnderConcurrentReads(t *testing.T) {
	rt := Route("/x", GET(regTestSchema{}, func(m *Method[regTestSchema]) {
		m.Case("a").Tags("t1", "t2").When(func(s *regTestSchema) bool { return true }).Reply(http.StatusOK, struct{}{})
		m.Default().Reply(http.StatusOK, struct{}{})
	}))
	ops := compileOne(t, rt)

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, op := range ops {
				_ = op.key.pattern
				for _, c := range op.cases {
					_ = c.name
					_ = len(c.tags)
				}
			}
		}()
	}
	wg.Wait()
}
