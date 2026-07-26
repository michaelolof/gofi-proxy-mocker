package mock

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type behaviorKind uint8

const (
	behaviorNone behaviorKind = iota
	behaviorDelay
	behaviorTimeout
	behaviorReset
	behaviorFlaky
	behaviorRetry
)

type behaviorDirective struct {
	kind  behaviorKind
	delay time.Duration
	rate  float64
	count int
}

type resolvedFailure struct {
	status  int
	headers http.Header
	body    []byte
}

type frozenSyntheticFailure struct {
	status  int
	headers http.Header
	value   any
}

type frozenDelayBehavior struct {
	def time.Duration
	max time.Duration
}

type frozenTimeoutBehavior struct {
	mode  TimeoutMode
	after time.Duration
}

type frozenFlakyBehavior struct {
	rate    float64
	failure *frozenSyntheticFailure
	random  RandomSource
}

type frozenRetryBehavior struct {
	count   int
	failure *frozenSyntheticFailure
}

type frozenBehaviorSet struct {
	failure *frozenSyntheticFailure
	delay   *frozenDelayBehavior
	timeout *frozenTimeoutBehavior
	reset   *ResetBehavior
	flaky   *frozenFlakyBehavior
	retry   *frozenRetryBehavior
}

type behaviorPrefix struct {
	prefix string
	set    frozenBehaviorSet
}

type retryState struct {
	mu     sync.Mutex
	counts map[string]int
}

func (s *retryState) shouldFail(key string, count int) bool {
	if count <= 0 {
		s.mu.Lock()
		delete(s.counts, key)
		s.mu.Unlock()
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.counts == nil {
		s.counts = make(map[string]int)
	}
	seen := s.counts[key]
	if seen < count {
		s.counts[key] = seen + 1
		return true
	}
	delete(s.counts, key)
	return false
}

func (s *retryState) reset() {
	s.mu.Lock()
	s.counts = make(map[string]int)
	s.mu.Unlock()
}

type lockedRand struct {
	mu sync.Mutex
	r  *rand.Rand
}

func newLockedRand() *lockedRand {
	return &lockedRand{r: rand.New(rand.NewSource(time.Now().UnixNano()))}
}

func (r *lockedRand) Float64() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.r.Float64()
}

type behaviorRuntime struct {
	header        string
	sessionHeader string
	prefixes      []behaviorPrefix
	retry         retryState
	onEvent       func(DecisionEvent)
}

func newBehaviorRuntime(config map[string]Behaviors, header string, sessionHeader string) (*behaviorRuntime, error) {
	if len(config) == 0 {
		return nil, nil
	}

	prefixes := make([]behaviorPrefix, 0, len(config))
	for rawPrefix, set := range config {
		prefix, err := normalizeBehaviorPrefix(rawPrefix)
		if err != nil {
			return nil, err
		}
		frozen, err := freezeBehaviorSet(prefix, set)
		if err != nil {
			return nil, err
		}
		prefixes = append(prefixes, behaviorPrefix{prefix: prefix, set: frozen})
	}

	sortBehaviorPrefixes(prefixes)
	return &behaviorRuntime{
		header:        header,
		sessionHeader: sessionHeader,
		prefixes:      prefixes,
	}, nil
}

func normalizeBehaviorPrefix(prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return "", configFieldErr("behaviors", "prefix must not be empty")
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	if len(prefix) > 1 {
		prefix = strings.TrimRight(prefix, "/")
		if prefix == "" {
			prefix = "/"
		}
	}
	return prefix, nil
}

func freezeBehaviorSet(prefix string, set Behaviors) (frozenBehaviorSet, error) {
	var out frozenBehaviorSet
	var errs []error

	if err := validateSyntheticFailure(fmt.Sprintf("behaviors[%q].failure", prefix), set.Failure); err != nil {
		errs = append(errs, err)
	}
	out.failure = freezeSyntheticFailure(set.Failure)

	if set.Delay != nil {
		if set.Delay.Default < 0 {
			errs = append(errs, configFieldErr(fmt.Sprintf("behaviors[%q].delay", prefix), "default must not be negative"))
		}
		if set.Delay.Max < 0 {
			errs = append(errs, configFieldErr(fmt.Sprintf("behaviors[%q].delay", prefix), "max must not be negative"))
		}
		if set.Delay.Max > 0 && set.Delay.Default > set.Delay.Max {
			errs = append(errs, configFieldErr(fmt.Sprintf("behaviors[%q].delay", prefix), "default must not exceed max"))
		}
		out.delay = &frozenDelayBehavior{def: set.Delay.Default, max: set.Delay.Max}
	}

	if set.Timeout != nil {
		mode := set.Timeout.Mode
		if mode == "" {
			mode = TimeoutHang
		}
		switch mode {
		case TimeoutHang, TimeoutClose:
		default:
			errs = append(errs, configFieldErr(fmt.Sprintf("behaviors[%q].timeout", prefix), fmt.Sprintf("unknown timeout mode %q", set.Timeout.Mode)))
		}
		if set.Timeout.After < 0 {
			errs = append(errs, configFieldErr(fmt.Sprintf("behaviors[%q].timeout", prefix), "after must not be negative"))
		}
		out.timeout = &frozenTimeoutBehavior{mode: mode, after: set.Timeout.After}
	}

	if set.Reset != nil {
		out.reset = &ResetBehavior{}
	}

	if set.Flaky != nil {
		if err := validateFiniteRate(fmt.Sprintf("behaviors[%q].flaky", prefix), set.Flaky.Rate); err != nil {
			errs = append(errs, err)
		}
		if err := validateSyntheticFailure(fmt.Sprintf("behaviors[%q].flaky.failure", prefix), set.Flaky.Failure); err != nil {
			errs = append(errs, err)
		}
		random := set.Flaky.Random
		if random == nil {
			random = newLockedRand()
		}
		out.flaky = &frozenFlakyBehavior{
			rate:    set.Flaky.Rate,
			failure: freezeSyntheticFailure(set.Flaky.Failure),
			random:  random,
		}
	}

	if set.Retry != nil {
		if set.Retry.Count < 0 {
			errs = append(errs, configFieldErr(fmt.Sprintf("behaviors[%q].retry", prefix), "count must not be negative"))
		}
		if err := validateSyntheticFailure(fmt.Sprintf("behaviors[%q].retry.failure", prefix), set.Retry.Failure); err != nil {
			errs = append(errs, err)
		}
		out.retry = &frozenRetryBehavior{
			count:   set.Retry.Count,
			failure: freezeSyntheticFailure(set.Retry.Failure),
		}
	}

	if len(errs) > 0 {
		return frozenBehaviorSet{}, errors.Join(errs...)
	}
	return out, nil
}

func freezeSyntheticFailure(in *SyntheticFailure) *frozenSyntheticFailure {
	if in == nil {
		return nil
	}
	status := in.Status
	if status == 0 {
		status = http.StatusServiceUnavailable
	}
	return &frozenSyntheticFailure{
		status:  status,
		headers: cloneHeader(in.Headers),
		value:   in.Value,
	}
}

func sortBehaviorPrefixes(prefixes []behaviorPrefix) {
	for i := 0; i < len(prefixes); i++ {
		for j := i + 1; j < len(prefixes); j++ {
			if len(prefixes[j].prefix) > len(prefixes[i].prefix) || (len(prefixes[j].prefix) == len(prefixes[i].prefix) && prefixes[j].prefix < prefixes[i].prefix) {
				prefixes[i], prefixes[j] = prefixes[j], prefixes[i]
			}
		}
	}
}

func (r *behaviorRuntime) middleware() DeliveryMiddleware {
	if r == nil {
		return nil
	}
	return func(ctx *DeliveryContext, next DeliveryNext) error {
		cfg, ok := r.match(ctx.Request.Path)
		if !ok {
			return next(ctx)
		}
		directive, ok := parseBehaviorDirective(ctx.Request.Headers.Get(r.header), cfg)
		if !ok {
			return next(ctx)
		}

		switch directive.kind {
		case behaviorDelay:
			r.emit(ctx, "delay")
			ctx.Response.Delay = directive.delay
			return next(ctx)
		case behaviorTimeout:
			r.emit(ctx, "timeout")
			return r.applyTimeout(ctx, cfg.timeout)
		case behaviorReset:
			r.emit(ctx, "reset")
			return ctx.CloseConnection()
		case behaviorFlaky:
			r.emit(ctx, "flaky")
			if cfg.flaky.random.Float64() < directive.rate {
				return sendSyntheticFailure(ctx, resolveSyntheticFailure(cfg.flaky.failure, cfg.failure))
			}
			return next(ctx)
		case behaviorRetry:
			r.emit(ctx, "retry")
			if r.retry.shouldFail(r.retryKey(ctx), directive.count) {
				return sendSyntheticFailure(ctx, resolveSyntheticFailure(cfg.retry.failure, cfg.failure))
			}
			return next(ctx)
		default:
			return next(ctx)
		}
	}
}

func (r *behaviorRuntime) emit(ctx *DeliveryContext, detail string) {
	if r == nil || r.onEvent == nil || ctx == nil || ctx.Request == nil {
		return
	}
	r.onEvent(DecisionEvent{
		Kind:      DecisionBehavior,
		Request:   DecisionRequest{Method: ctx.Request.Method, Path: ctx.Request.Path},
		Operation: ctx.Operation,
		Case:      ctx.Case,
		Detail:    detail,
	})
}

func (r *behaviorRuntime) applyTimeout(ctx *DeliveryContext, cfg *frozenTimeoutBehavior) error {
	switch cfg.mode {
	case TimeoutClose:
		if cfg.after > 0 {
			if err := ctx.Wait(cfg.after); err != nil {
				return nil
			}
		}
		return ctx.CloseConnection()
	default:
		return ctx.Hang()
	}
}

func (r *behaviorRuntime) retryKey(ctx *DeliveryContext) string {
	var b strings.Builder
	b.WriteString(ctx.Request.Method)
	b.WriteByte('|')
	b.WriteString(ctx.Operation.Pattern)
	if r.sessionHeader != "" {
		b.WriteByte('|')
		b.WriteString(ctx.Request.Headers.Get(r.sessionHeader))
	}
	return b.String()
}

func (r *behaviorRuntime) match(path string) (frozenBehaviorSet, bool) {
	for _, prefix := range r.prefixes {
		if pathMatchesBehaviorPrefix(path, prefix.prefix) {
			return prefix.set, true
		}
	}
	return frozenBehaviorSet{}, false
}

func pathMatchesBehaviorPrefix(path string, prefix string) bool {
	if prefix == "/" {
		return true
	}
	if path == prefix {
		return true
	}
	return strings.HasPrefix(path, prefix+"/")
}

func parseBehaviorDirective(raw string, cfg frozenBehaviorSet) (behaviorDirective, bool) {
	if strings.TrimSpace(raw) == "" {
		return behaviorDirective{}, false
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name := part
		value := ""
		if idx := strings.Index(part, "="); idx >= 0 {
			name = strings.TrimSpace(part[:idx])
			value = strings.TrimSpace(part[idx+1:])
		}
		switch name {
		case "delay":
			if cfg.delay == nil {
				continue
			}
			delay, ok := parseDelayDirective(value, cfg.delay)
			if ok {
				return behaviorDirective{kind: behaviorDelay, delay: delay}, true
			}
		case "timeout":
			if cfg.timeout == nil || value != "" {
				continue
			}
			return behaviorDirective{kind: behaviorTimeout}, true
		case "reset":
			if cfg.reset == nil || value != "" {
				continue
			}
			return behaviorDirective{kind: behaviorReset}, true
		case "flaky":
			if cfg.flaky == nil {
				continue
			}
			rate, ok := parseFlakyDirective(value, cfg.flaky)
			if ok {
				return behaviorDirective{kind: behaviorFlaky, rate: rate}, true
			}
		case "retry":
			if cfg.retry == nil {
				continue
			}
			count, ok := parseRetryDirective(value, cfg.retry)
			if ok {
				return behaviorDirective{kind: behaviorRetry, count: count}, true
			}
		}
	}
	return behaviorDirective{}, false
}

func parseDelayDirective(value string, cfg *frozenDelayBehavior) (time.Duration, bool) {
	delay := cfg.def
	if value != "" {
		ms, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(ms) || math.IsInf(ms, 0) || ms < 0 {
			return 0, false
		}
		delay = time.Duration(ms * float64(time.Millisecond))
	}
	if cfg.max > 0 && delay > cfg.max {
		delay = cfg.max
	}
	return delay, true
}

func parseFlakyDirective(value string, cfg *frozenFlakyBehavior) (float64, bool) {
	rate := cfg.rate
	if value != "" {
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed < 0 || parsed > 1 {
			return 0, false
		}
		rate = parsed
	}
	if rate < 0 || rate > 1 {
		return 0, false
	}
	return rate, true
}

func parseRetryDirective(value string, cfg *frozenRetryBehavior) (int, bool) {
	count := cfg.count
	if value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 {
			return 0, false
		}
		count = parsed
	}
	if count < 0 {
		return 0, false
	}
	return count, true
}

func resolveSyntheticFailure(override *frozenSyntheticFailure, prefix *frozenSyntheticFailure) resolvedFailure {
	selected := override
	if selected == nil {
		selected = prefix
	}
	if selected == nil {
		selected = defaultSyntheticFailure()
	}

	body, contentType, err := encodeFailureBody(selected.value)
	if err != nil {
		body = []byte(`{"error":"mock failure"}`)
		contentType = "application/json"
	}

	headers := cloneHeader(selected.headers)
	if headers == nil {
		headers = make(http.Header)
	}
	if body != nil && headers.Get("Content-Type") == "" && contentType != "" {
		headers.Set("Content-Type", contentType)
	}
	return resolvedFailure{
		status:  selected.status,
		headers: headers,
		body:    body,
	}
}

func defaultSyntheticFailure() *frozenSyntheticFailure {
	return &frozenSyntheticFailure{
		status: http.StatusServiceUnavailable,
		value: struct {
			Error string `json:"error"`
		}{Error: "mock failure"},
	}
}

func encodeFailureBody(value any) ([]byte, string, error) {
	switch v := value.(type) {
	case nil:
		return nil, "", nil
	case []byte:
		return append([]byte(nil), v...), "application/octet-stream", nil
	case string:
		return []byte(v), "text/plain; charset=utf-8", nil
	default:
		body, err := json.Marshal(v)
		if err != nil {
			return nil, "", err
		}
		return body, "application/json", nil
	}
}

func sendSyntheticFailure(ctx *DeliveryContext, failure resolvedFailure) error {
	return ctx.SendRaw(failure.status, failure.headers, failure.body)
}
