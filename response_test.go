package mock

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"sync"
	"testing"
	"time"
)

type resolveTestSchema struct {
	Request struct {
		Query struct {
			Plan string
		}
	}
}

type resolveTestBody struct {
	Tags []string
	Meta map[string]string
}

func singleOp(t *testing.T, configure func(m *Method[resolveTestSchema])) *operationDefinition {
	t.Helper()
	ops := compileOne(t, Route("/x", GET(resolveTestSchema{}, configure)))
	return &ops[0]
}

func TestResolve_FirstMatchWinsAndShortCircuits(t *testing.T) {
	var evaluated []string
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Case("a").WhenE(func(s *resolveTestSchema) (bool, error) {
			evaluated = append(evaluated, "a")
			return false, nil
		}).Reply(http.StatusOK, resolveTestBody{})
		m.Case("b").WhenE(func(s *resolveTestSchema) (bool, error) {
			evaluated = append(evaluated, "b")
			return true, nil
		}).Reply(http.StatusTeapot, resolveTestBody{})
		m.Case("c").WhenE(func(s *resolveTestSchema) (bool, error) {
			evaluated = append(evaluated, "c") // must never run: b already matched
			return true, nil
		}).Reply(http.StatusOK, resolveTestBody{})
	})

	result, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.kind != resolutionMatch || result.caseMatch.Name != "b" {
		t.Fatalf("want case b to match, got %+v", result)
	}
	if result.response.Status != http.StatusTeapot {
		t.Fatalf("want 418, got %d", result.response.Status)
	}
	if got := evaluated; len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("want [a b] evaluated, c must be skipped; got %v", got)
	}
}

func TestResolve_ANDWithinACaseShortCircuits(t *testing.T) {
	var evaluated []string
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Case("multi").
			WhenE(func(s *resolveTestSchema) (bool, error) { evaluated = append(evaluated, "1"); return true, nil }).
			WhenE(func(s *resolveTestSchema) (bool, error) { evaluated = append(evaluated, "2"); return false, nil }).
			WhenE(func(s *resolveTestSchema) (bool, error) { evaluated = append(evaluated, "3"); return true, nil }).
			Reply(http.StatusOK, resolveTestBody{})
		m.Default().Reply(http.StatusAccepted, resolveTestBody{})
	})

	result, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.caseMatch.Name != "default" {
		t.Fatalf("want default to match after case 'multi' fails, got %+v", result)
	}
	if len(evaluated) != 2 || evaluated[0] != "1" || evaluated[1] != "2" {
		t.Fatalf("want [1 2] (predicate 3 skipped after AND short-circuit), got %v", evaluated)
	}
}

func TestResolve_PredicateErrorStopsResolution(t *testing.T) {
	boom := errors.New("boom")
	var laterRan bool
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Case("errors").WhenE(func(s *resolveTestSchema) (bool, error) { return false, boom }).
			Reply(http.StatusOK, resolveTestBody{})
		m.Default().ReplyFunc(http.StatusOK, func(s *resolveTestSchema) (any, error) {
			laterRan = true
			return resolveTestBody{}, nil
		})
	})

	_, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if err == nil || !errors.Is(err, boom) {
		t.Fatalf("want wrapped boom error, got %v", err)
	}
	if laterRan {
		t.Fatal("later case must not run after a predicate error")
	}
}

func TestResolve_MissWhenNoCaseMatches(t *testing.T) {
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Case("never").When(func(s *resolveTestSchema) bool { return false }).Reply(http.StatusOK, resolveTestBody{})
	})
	result, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.kind != resolutionMiss {
		t.Fatalf("want a miss, got %+v", result)
	}
}

func TestResolve_ReplyForms_StaticDynamicAndFull(t *testing.T) {
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Case("static").When(func(s *resolveTestSchema) bool { return s.Request.Query.Plan == "static" }).
			Reply(http.StatusOK, resolveTestBody{Tags: []string{"static"}})
		m.Case("dynamic").When(func(s *resolveTestSchema) bool { return s.Request.Query.Plan == "dynamic" }).
			ReplyFunc(http.StatusCreated, func(s *resolveTestSchema) (any, error) {
				return resolveTestBody{Tags: []string{"from-" + s.Request.Query.Plan}}, nil
			})
		m.Case("full").When(func(s *resolveTestSchema) bool { return s.Request.Query.Plan == "full" }).
			ReplyResponse(func(s *resolveTestSchema) (ResponseValue, error) {
				return ResponseValue{
					Status:  http.StatusTooManyRequests,
					Value:   resolveTestBody{Tags: []string{"full"}},
					Headers: http.Header{"Retry-After": []string{"3"}},
					Delay:   5 * time.Millisecond,
				}, nil
			})
		m.Case("replyfunc error").When(func(s *resolveTestSchema) bool { return s.Request.Query.Plan == "err" }).
			ReplyFunc(http.StatusOK, func(s *resolveTestSchema) (any, error) {
				return nil, errors.New("reply blew up")
			})
		m.Default().Reply(http.StatusOK, resolveTestBody{})
	})

	staticRes, err := resolveOperation(def, &Request{}, &resolveTestSchema{Request: struct{ Query struct{ Plan string } }{Query: struct{ Plan string }{Plan: "static"}}})
	if err != nil || staticRes.response.Status != http.StatusOK {
		t.Fatalf("static: got %+v err=%v", staticRes, err)
	}

	dynSchema := &resolveTestSchema{}
	dynSchema.Request.Query.Plan = "dynamic"
	dynRes, err := resolveOperation(def, &Request{}, dynSchema)
	if err != nil {
		t.Fatalf("dynamic: unexpected error %v", err)
	}
	body := dynRes.response.Value.(resolveTestBody)
	if dynRes.response.Status != http.StatusCreated || body.Tags[0] != "from-dynamic" {
		t.Fatalf("dynamic: got %+v", dynRes)
	}

	fullSchema := &resolveTestSchema{}
	fullSchema.Request.Query.Plan = "full"
	fullRes, err := resolveOperation(def, &Request{}, fullSchema)
	if err != nil {
		t.Fatalf("full: unexpected error %v", err)
	}
	if fullRes.response.Status != http.StatusTooManyRequests ||
		fullRes.response.Headers.Get("Retry-After") != "3" ||
		fullRes.response.Delay != 5*time.Millisecond {
		t.Fatalf("full: got %+v", fullRes.response)
	}

	errSchema := &resolveTestSchema{}
	errSchema.Request.Query.Plan = "err"
	_, err = resolveOperation(def, &Request{}, errSchema)
	if err == nil {
		t.Fatal("want an error identity for a failing ReplyFunc")
	}
}

func TestResolve_ReplyResponseHeadersDelayExclusiveWithBuilderMethods(t *testing.T) {
	r := newRegistry()
	r.add(Route("/x", GET(resolveTestSchema{}, func(m *Method[resolveTestSchema]) {
		m.Default().Headers(http.Header{"X": []string{"1"}}).ReplyResponse(func(s *resolveTestSchema) (ResponseValue, error) {
			return ResponseValue{Status: http.StatusOK}, nil
		})
	})))
	if _, _, err := r.freeze(freezeOptions{}); err == nil {
		t.Fatal("want an error combining Headers with ReplyResponse")
	}
}

func TestResolve_InvalidStatusRejected(t *testing.T) {
	r := newRegistry()
	r.add(Route("/x", GET(resolveTestSchema{}, func(m *Method[resolveTestSchema]) {
		m.Default().Reply(70000, resolveTestBody{})
	})))
	if _, _, err := r.freeze(freezeOptions{}); err == nil {
		t.Fatal("want an error for an out-of-range status")
	}
}

func TestResolve_NegativeDelayRejected(t *testing.T) {
	r := newRegistry()
	r.add(Route("/x", GET(resolveTestSchema{}, func(m *Method[resolveTestSchema]) {
		m.Default().Delay(-time.Second).Reply(http.StatusOK, resolveTestBody{})
	})))
	if _, _, err := r.freeze(freezeOptions{}); err == nil {
		t.Fatal("want an error for a negative delay")
	}
}

func TestResolve_StaticFixtureUnchangedAcrossSequentialAndConcurrentRequests(t *testing.T) {
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Default().Reply(http.StatusOK, resolveTestBody{Tags: []string{"base"}, Meta: map[string]string{"k": "v"}})
	})

	first, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	firstBody := first.response.Value.(resolveTestBody)
	firstBody.Tags[0] = "mutated"
	firstBody.Meta["k"] = "mutated"

	second, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	secondBody := second.response.Value.(resolveTestBody)
	if secondBody.Tags[0] != "base" || secondBody.Meta["k"] != "v" {
		t.Fatalf("mutating one resolved response leaked into the next: %+v", secondBody)
	}

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			b := res.response.Value.(resolveTestBody)
			b.Tags[0] = "raced"
			b.Meta["k"] = "raced"
		}()
	}
	wg.Wait()

	third, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	thirdBody := third.response.Value.(resolveTestBody)
	if thirdBody.Tags[0] != "base" || thirdBody.Meta["k"] != "v" {
		t.Fatalf("concurrent resolution corrupted the base fixture: %+v", thirdBody)
	}
}

func TestResolve_HeaderAliasingIsIndependentPerResolution(t *testing.T) {
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Default().Headers(http.Header{"X-Mock": []string{"1"}}).Reply(http.StatusOK, resolveTestBody{})
	})

	first, _ := resolveOperation(def, &Request{}, &resolveTestSchema{})
	first.response.Headers.Set("X-Mock", "mutated")

	second, _ := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if second.response.Headers.Get("X-Mock") != "1" {
		t.Fatalf("header map aliased across resolutions: %v", second.response.Headers)
	}
}

func TestWaitDelay_CompletesAfterDuration(t *testing.T) {
	start := time.Now()
	err := waitDelay(context.Background(), 20*time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if time.Since(start) < 20*time.Millisecond {
		t.Fatal("waitDelay returned before the delay elapsed")
	}
}

func TestWaitDelay_ZeroIsANoOp(t *testing.T) {
	start := time.Now()
	if err := waitDelay(context.Background(), 0); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if time.Since(start) > 5*time.Millisecond {
		t.Fatal("zero delay should return immediately")
	}
}

func TestWaitDelay_CancelsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	err := waitDelay(ctx, time.Hour)
	elapsed := time.Since(start)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("waitDelay did not return promptly on cancellation: %v", elapsed)
	}
}

func TestWaitDelay_DoesNotLeakGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	for range 100 {
		_ = waitDelay(context.Background(), time.Millisecond)
	}
	// Give any stray goroutines a moment to exit before sampling.
	time.Sleep(50 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before+5 {
		t.Fatalf("possible goroutine leak: before=%d after=%d", before, after)
	}
}

func TestResolve_WhenRequestSeesRawSnapshotAlongsideBoundSchema(t *testing.T) {
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Case("raw").WhenRequest(func(r *Request, s *resolveTestSchema) bool {
			return r.Method == "POST" && s.Request.Query.Plan == "gold"
		}).Reply(http.StatusOK, resolveTestBody{Tags: []string{"raw-matched"}})
		m.Default().Reply(http.StatusOK, resolveTestBody{Tags: []string{"default"}})
	})

	schema := &resolveTestSchema{}
	schema.Request.Query.Plan = "gold"

	result, err := resolveOperation(def, &Request{Method: "POST"}, schema)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.caseMatch.Name != "raw" {
		t.Fatalf("want the WhenRequest case to match, got %+v", result)
	}
}

func TestResolve_MixedPredicateKindsInterleaveInDeclarationOrder(t *testing.T) {
	var order []string
	def := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Case("mixed").
			When(func(s *resolveTestSchema) bool { order = append(order, "when"); return true }).
			WhenRequest(func(r *Request, s *resolveTestSchema) bool { order = append(order, "whenrequest"); return true }).
			WhenE(func(s *resolveTestSchema) (bool, error) { order = append(order, "whene"); return true, nil }).
			Reply(http.StatusOK, resolveTestBody{})
	})

	_, err := resolveOperation(def, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"when", "whenrequest", "whene"}
	if len(order) != len(want) {
		t.Fatalf("want %v, got %v", want, order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("want %v, got %v", want, order)
		}
	}
}

// TestResolve_MatchedNilBodyIsDistinctFromAMiss proves the typed miss
// (resolutionMiss) and a real match whose Value happens to be nil never
// collapse into the same observable outcome.
func TestResolve_MatchedNilBodyIsDistinctFromAMiss(t *testing.T) {
	matched := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Default().Reply(http.StatusNoContent, nil)
	})
	missed := singleOp(t, func(m *Method[resolveTestSchema]) {
		m.Case("never").When(func(s *resolveTestSchema) bool { return false }).Reply(http.StatusOK, resolveTestBody{})
	})

	matchResult, err := resolveOperation(matched, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	missResult, err := resolveOperation(missed, &Request{}, &resolveTestSchema{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if matchResult.kind != resolutionMatch {
		t.Fatalf("want a match with a nil body, got kind=%v", matchResult.kind)
	}
	if matchResult.response.Value != nil {
		t.Fatalf("want a nil response value, got %v", matchResult.response.Value)
	}
	if missResult.kind != resolutionMiss {
		t.Fatalf("want a miss, got kind=%v", missResult.kind)
	}
	if matchResult.kind == missResult.kind {
		t.Fatal("a matched nil-body response and a miss must not share the same resolutionKind")
	}
}
