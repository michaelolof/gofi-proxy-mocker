package mock

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/michaelolof/gofi"
)

func TestWS10_StartupFailuresAccumulateInDeterministicOrder(t *testing.T) {
	_, err := New(Config{
		Production: true,
		Focus:      []string{"only"},
		ResponseFields: ResponseFields{
			Enabled: true,
		},
		Behaviors: map[string]Behaviors{
			"/": {Reset: &ResetBehavior{}},
		},
	}, Group("",
		Route("/dup", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("one"))
		})),
		Route("/dup", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("two"))
		})),
	))
	if err == nil {
		t.Fatal("want accumulated startup errors")
	}

	text := err.Error()
	want := []string{
		"responseFields: Config.ResponseFields must be disabled in production mode",
		"behaviors: Config.Behaviors must be disabled in production mode",
		"GET /dup: duplicate registration of this method and path",
		"focus: Config.Focus must be empty in production mode",
	}
	last := -1
	for _, piece := range want {
		idx := strings.Index(text, piece)
		if idx < 0 {
			t.Fatalf("want %q in %q", piece, text)
		}
		if idx < last {
			t.Fatalf("want deterministic ordering, %q appeared before an earlier error in %q", piece, text)
		}
		last = idx
	}
}

func TestWS10_RuntimeErrorMappingAndRedaction(t *testing.T) {
	var got *RuntimeError
	s := newTestServer(t, Config{
		Hooks: Hooks{
			Error: func(err *RuntimeError) { got = err },
		},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Case("boom").WhenE(func(*deliverySchema) (bool, error) {
			return false, errors.New("secret predicate detail")
		}).Reply(http.StatusOK, deliveryBase("ok"))
	})))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d: %s", resp.StatusCode, resp.Body)
	}
	body := string(resp.Body)
	if strings.Contains(body, "secret predicate detail") {
		t.Fatalf("client body leaked internal detail: %s", body)
	}
	if !strings.Contains(body, "internal mock error") {
		t.Fatalf("want generic internal mock error body, got %s", body)
	}
	if got == nil {
		t.Fatal("want runtime error hook called")
	}
	if got.Kind != ErrorPredicate || got.Operation.Pattern != "/x" || got.Case.Name != "boom" {
		t.Fatalf("unexpected runtime error: %+v", got)
	}
	if !errors.Is(got, errors.New("secret predicate detail")) && !strings.Contains(got.Error(), "secret predicate detail") {
		t.Fatalf("want wrapped cause retained, got %v", got)
	}
}

func TestWS10_ErrorAfterTerminalOwnershipDoesNotTriggerSecondResponse(t *testing.T) {
	var got *RuntimeError
	s := newTestServer(t, Config{
		Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
			if err := c.SendRaw(http.StatusTeapot, http.Header{"Content-Type": []string{"text/plain"}}, []byte("owned")); err != nil {
				return err
			}
			return errors.New("late middleware error")
		}},
		Hooks: Hooks{
			Error: func(err *RuntimeError) { got = err },
		},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Reply(http.StatusOK, deliveryBase("ok"))
	})))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusTeapot || string(resp.Body) != "owned" {
		t.Fatalf("want raw-owned response preserved, got %d: %s", resp.StatusCode, resp.Body)
	}
	if got == nil || got.Kind != ErrorMiddleware {
		t.Fatalf("want middleware runtime error hook, got %+v", got)
	}
}

func TestWS10_FocusWarningsDecisionHooksAndInspection(t *testing.T) {
	var warnings []string
	var events []DecisionEvent
	var mu sync.Mutex

	s := newTestServer(t, Config{
		Focus: []string{"keep"},
		Docs:  Docs{Enabled: true},
		Behaviors: map[string]Behaviors{
			"/kept": {Retry: &RetryBehavior{Count: 1}},
		},
		Hooks: Hooks{
			Warning: func(message string) {
				mu.Lock()
				warnings = append(warnings, message)
				mu.Unlock()
			},
			Decision: func(event DecisionEvent) {
				mu.Lock()
				events = append(events, event)
				mu.Unlock()
			},
		},
	}, Group("",
		Route("/kept", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Info(Operation{ID: "kept", Summary: "Kept", Tags: []string{"keep"}})
			m.Default().Reply(http.StatusOK, deliveryBase("ok"))
		})),
		Route("/dropped", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Info(Operation{ID: "dropped", Summary: "Dropped", Tags: []string{"drop"}})
			m.Default().Reply(http.StatusOK, deliveryBase("gone"))
		})),
	))

	if len(warnings) != 1 || !strings.Contains(warnings[0], "excluded_operations=1") {
		t.Fatalf("want one focus warning with excluded count, got %v", warnings)
	}

	_, _ = s.router.Test(gofi.TestOptions{
		Method:  http.MethodGet,
		Path:    "/kept",
		Headers: map[string]string{defaultBehaviorHeader: "retry", "Authorization": "secret"},
	})
	_, _ = s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/missing"})

	if len(events) < 3 {
		t.Fatalf("want decision events for match/behavior/fallback, got %v", events)
	}
	var kinds []DecisionKind
	for _, event := range events {
		kinds = append(kinds, event.Kind)
		if strings.Contains(event.Detail, "secret") || strings.Contains(event.Request.Path, "Authorization") {
			t.Fatalf("event leaked sensitive data: %+v", event)
		}
	}
	if !containsDecision(kinds, DecisionMatch) || !containsDecision(kinds, DecisionBehavior) || !containsDecision(kinds, DecisionFallback) {
		t.Fatalf("want match/behavior/fallback events, got %v", kinds)
	}

	inspect := s.Inspect()
	if !inspect.Focus.Active || inspect.Focus.ExcludedOps != 1 {
		t.Fatalf("unexpected focus inspection: %+v", inspect.Focus)
	}
	if inspect.Docs.Path != "/docs" || inspect.Docs.SpecPath != "/docs/q/openapi" || !inspect.Docs.Enabled {
		t.Fatalf("unexpected docs inspection: %+v", inspect.Docs)
	}
	if !inspect.Unsafe.Focus || !inspect.Unsafe.Behaviors || inspect.Unsafe.ResponseFields {
		t.Fatalf("unexpected unsafe inspection: %+v", inspect.Unsafe)
	}
	if len(inspect.Operations) != 1 || inspect.Operations[0].Pattern != "/kept" {
		t.Fatalf("unexpected operations inspection: %+v", inspect.Operations)
	}
}

func TestWS10_InspectConcurrentReadsAreRaceSafe(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Reply(http.StatusOK, deliveryBase("ok"))
	})))

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := s.Inspect()
			if len(got.Operations) != 1 || got.Operations[0].Pattern != "/x" {
				t.Errorf("unexpected inspection: %+v", got)
			}
		}()
	}
	wg.Wait()
}

func containsDecision(kinds []DecisionKind, want DecisionKind) bool {
	for _, kind := range kinds {
		if kind == want {
			return true
		}
	}
	return false
}
