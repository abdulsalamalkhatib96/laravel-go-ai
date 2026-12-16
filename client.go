package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"sync"
	"time"
)

type Metric struct {
	Estimated Cost
	Source    ModelRef
	Elapsed   time.Duration
	Usage     Usage
	Err       error
}

// Reserve is called for each attempt. A nil usage means consumption is unknown.
type Reserve func(context.Context, ModelRef, int, int) (settle func(*Usage), err error)
type Config struct {
	Price                                                                  func(ModelRef) (Price, bool)
	MaxInputTokens                                                         int
	EstimateInput                                                          func(ModelRef, Request) int
	Timeout                                                                time.Duration
	MaxConcurrent, MaxInputBytes, MaxOutputBytes, MaxOutputTokens, Retries int
	Reserve                                                                Reserve
	Observe                                                                func(Metric)
}
type Client struct {
	cfg       Config
	slots     chan struct{}
	providers map[string]Provider
}

func New(cfg Config, regs ...ProviderRegistration) (*Client, error) {
	if cfg.Timeout == 0 {
		cfg.Timeout = time.Minute
	}
	if cfg.MaxConcurrent == 0 {
		cfg.MaxConcurrent = 16
	}
	if cfg.MaxInputBytes == 0 {
		cfg.MaxInputBytes = 1 << 20
	}
	if cfg.MaxOutputBytes == 0 {
		cfg.MaxOutputBytes = 1 << 20
	}
	if cfg.MaxOutputTokens == 0 {
		cfg.MaxOutputTokens = 1024
	}
	if cfg.MaxInputTokens < 0 || cfg.MaxInputTokens > 0 && cfg.EstimateInput == nil || len(regs) == 0 || cfg.Timeout < 0 || cfg.MaxConcurrent < 1 || cfg.MaxConcurrent > 65536 || cfg.MaxInputBytes < 1 || cfg.MaxOutputBytes < 1 || cfg.MaxOutputTokens < 1 || cfg.Retries < 0 || cfg.Retries > 5 {
		return nil, ErrInvalid
	}
	c := &Client{cfg, make(chan struct{}, cfg.MaxConcurrent), map[string]Provider{}}
	for _, r := range regs {
		if r.Name == "" || r.Provider == nil || c.providers[r.Name] != nil {
			return nil, ErrInvalid
		}
		c.providers[r.Name] = r.Provider
	}
	return c, nil
}

var nameRE = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

func (c *Client) prepare(m ModelRef, r *Request, stream bool) (Provider, int, error) {
	p := c.providers[m.Provider]
	if p == nil || m.Model == "" {
		return nil, 0, ErrUnsupported
	}
	cap := p.Capabilities(m.Model)
	if !cap.Text || stream && !cap.Streaming || len(r.Tools) > 0 && !cap.Tools || r.Schema != nil && !cap.Structured || r.Schema != nil && (stream || len(r.Tools) > 0) {
		return nil, 0, ErrUnsupported
	}
	r.Model = m.Model
	if r.MaxTokens == 0 {
		r.MaxTokens = c.cfg.MaxOutputTokens
	}
	if r.MaxTokens < 1 || r.MaxTokens > c.cfg.MaxOutputTokens || len(r.Messages) == 0 {
		return nil, 0, ErrInvalid
	}
	if r.Schema != nil && r.Schema.Check() != nil {
		return nil, 0, ErrUnsupportedSchema
	}
	defs := map[string]Schema{}
	for _, t := range r.Tools {
		if !nameRE.MatchString(t.Name) || defs[t.Name] != nil {
			return nil, 0, ErrInvalid
		}
		if t.Input.Check() != nil {
			return nil, 0, ErrUnsupportedSchema
		}
		defs[t.Name] = t.Input
	}
	pending := map[string]string{}
	for i, msg := range r.Messages {
		if len(msg.Parts) == 0 {
			return nil, 0, ErrInvalid
		}
		switch msg.Role {
		case System:
			if i != 0 {
				return nil, 0, ErrInvalid
			}
		case User, Assistant, Tool:
		default:
			return nil, 0, ErrInvalid
		}
		if len(pending) > 0 && msg.Role != Tool {
			return nil, 0, ErrInvalid
		}
		for _, v := range msg.Parts {
			switch {
			case v.Call != nil:
				a := v.Call
				if msg.Role != Assistant || v.Text != "" || v.Result != nil || a.ID == "" || pending[a.ID] != "" || defs[a.Name].Validate(a.Arguments) != nil {
					return nil, 0, ErrInvalid
				}
				pending[a.ID] = a.Name
			case v.Result != nil:
				a := v.Result
				if msg.Role != Tool || v.Text != "" || a.Name == "" || pending[a.ID] != a.Name {
					return nil, 0, ErrInvalid
				}
				if _, e := ParseJSON(a.Data); e != nil {
					return nil, 0, ErrInvalid
				}
				delete(pending, a.ID)
			default:
				if msg.Role == Tool || v.Text == "" {
					return nil, 0, ErrInvalid
				}
			}
		}
	}
	if len(pending) > 0 {
		return nil, 0, ErrInvalid
	}
	b, e := json.Marshal(r)
	if e != nil || len(b) > c.cfg.MaxInputBytes {
		return nil, 0, ErrInvalid
	}
	if c.cfg.MaxInputTokens > 0 {
		n := c.cfg.EstimateInput(m, *r)
		if n < 1 || n > c.cfg.MaxInputTokens {
			return nil, 0, ErrBudget
		}
	}
	return p, len(b), nil
}

// Preserve provider errors and usage, but never replay attempts which may
// have produced output or consumed tokens, even on a reported overload.
func attemptResult(u *Usage, hasOutput bool, err error) (*Usage, error) {
	var reported interface{ ReportedUsage() Usage }
	if *u == (Usage{}) && errors.As(err, &reported) {
		*u = reported.ReportedUsage()
	}
	if *u == (Usage{}) {
		u = nil
	}
	var rejection *Failure
	if !errors.Is(err, ErrAmbiguous) && (u != nil || hasOutput) && errors.As(err, &rejection) && (rejection.Kind == ErrTransient || rejection.Kind == ErrRateLimit) {
		err = errors.Join(ErrAmbiguous, err)
	}
	return u, err
}

type doneFunc func(*Usage, error)

func (c *Client) run(parent context.Context, m ModelRef, n, maxOut int, fn func(context.Context) (*Usage, error), stream bool) (doneFunc, error) {
	ctx, cancel := context.WithTimeout(parent, c.cfg.Timeout)
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	}
	release := func() { <-c.slots; cancel() }
	for attempt := 0; ; attempt++ {
		if e := ctx.Err(); e != nil {
			release()
			return nil, e
		}
		start := time.Now()
		var settle func(*Usage)
		var e error
		if c.cfg.Reserve != nil {
			settle, e = c.cfg.Reserve(ctx, m, n, maxOut)
			if e != nil {
				release()
				return nil, e
			}
		}
		report := func(u *Usage, e error) {
			if settle != nil {
				settle(u)
			}
			if c.cfg.Observe != nil {
				v := Metric{Source: m, Elapsed: time.Since(start), Err: e}
				if u != nil {
					v.Usage = *u
				}
				if c.cfg.Price != nil {
					if price, ok := c.cfg.Price(m); ok {
						amount, known := v.Usage.Estimate(price)
						v.Estimated = Cost{amount, price.Currency, price.Date, known}
					}
				}
				c.cfg.Observe(v)
			}
		}
		u, e := fn(ctx)
		if e == nil && stream {
			return func(u *Usage, e error) { release(); report(u, e) }, nil
		}
		report(u, e)
		var f *Failure
		if attempt >= c.cfg.Retries || errors.Is(e, ErrAmbiguous) || !errors.As(e, &f) || (f.Kind != ErrRateLimit && f.Kind != ErrTransient) {
			release()
			return nil, e
		}
		wait := time.Duration(100+rand.IntN(100)) * time.Millisecond << attempt
		if f.RetryAfter > wait {
			wait = f.RetryAfter
		}
		select {
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}
func (c *Client) Generate(ctx context.Context, m ModelRef, r Request) (out Response, err error) {
	p, n, e := c.prepare(m, &r, false)
	if e != nil {
		return out, e
	}
	_, err = c.run(ctx, m, n, r.MaxTokens, func(ctx context.Context) (*Usage, error) {
		var e error
		out, e = p.Generate(ctx, r)
		out.Source = m
		if e != nil {
			return attemptResult(&out.Usage, len(out.Parts) > 0, e)
		}
		if e = FinishError(out.FinishReason); e != nil {
			return &out.Usage, e
		}
		b, e := json.Marshal(out.Parts)
		if e != nil {
			return &out.Usage, ErrStructured
		}
		if len(out.Parts) == 0 {
			return &out.Usage, ErrProvider
		}
		if len(b) > c.cfg.MaxOutputBytes {
			return &out.Usage, ErrTruncated
		}
		ids := map[string]bool{}
		for _, v := range out.Parts {
			if v.Result != nil || v.Text == "" && v.Call == nil {
				return &out.Usage, ErrProvider
			}
			if a := v.Call; a != nil {
				if ids[a.ID] || a.ID == "" || v.Text != "" {
					return &out.Usage, ErrProvider
				}
				ids[a.ID] = true
				valid := false
				for _, d := range r.Tools {
					if d.Name == a.Name && d.Input.Validate(a.Arguments) == nil {
						valid = true
					}
				}
				if !valid {
					return &out.Usage, ErrStructured
				}
			}
		}
		if r.Schema != nil {
			e = r.Schema.Validate([]byte(out.Text()))
		}
		return &out.Usage, e
	}, false)
	if err != nil {
		out.Parts = nil
	}
	return
}
func (c *Client) Embed(ctx context.Context, m ModelRef, r EmbeddingRequest) (out EmbeddingResponse, err error) {
	p, ok := c.providers[m.Provider].(Embedder)
	if !ok || !c.providers[m.Provider].Capabilities(m.Model).Embeddings {
		return out, ErrUnsupported
	}
	r.Model = m.Model
	b, _ := json.Marshal(r)
	if len(r.Input) == 0 || len(b) > c.cfg.MaxInputBytes || r.Dimensions < 0 {
		return out, ErrInvalid
	}
	for _, s := range r.Input {
		if s == "" {
			return out, ErrInvalid
		}
	}
	_, err = c.run(ctx, m, len(b), 0, func(ctx context.Context) (*Usage, error) {
		var e error
		out, e = p.Embed(ctx, r)
		out.Source = m
		if e != nil {
			return attemptResult(&out.Usage, len(out.Vectors) > 0, e)
		}
		if len(out.Vectors) != len(r.Input) {
			return attemptResult(&out.Usage, true, ErrProvider)
		}
		d := len(out.Vectors[0])
		if d == 0 || r.Dimensions != 0 && r.Dimensions != d {
			return attemptResult(&out.Usage, true, ErrProvider)
		}
		if d > c.cfg.MaxOutputBytes/4/len(out.Vectors) {
			out.Vectors = nil
			return attemptResult(&out.Usage, true, ErrTruncated)
		}
		for _, v := range out.Vectors {
			if len(v) != d {
				return attemptResult(&out.Usage, true, ErrProvider)
			}
			for _, value := range v {
				if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
					out.Vectors = nil
					return attemptResult(&out.Usage, true, ErrProvider)
				}
			}
		}
		out.Dimensions = d
		return &out.Usage, nil
	}, false)
	if err != nil {
		out.Vectors = nil
		out.Dimensions = 0
	}
	return
}

type managed struct {
	Stream
	once   sync.Once
	done   doneFunc
	source ModelRef
	left   int
	usage  Usage
	ids    map[string]bool
	tools  map[string]Schema
	mu     sync.Mutex
}

func (c *Client) Stream(ctx context.Context, m ModelRef, r Request) (Stream, error) {
	p, n, e := c.prepare(m, &r, true)
	if e != nil {
		return nil, e
	}
	s := &managed{source: m, left: c.cfg.MaxOutputBytes, ids: map[string]bool{}, tools: map[string]Schema{}}
	for _, d := range r.Tools {
		s.tools[d.Name] = slices.Clone(d.Input)
	}
	var callCtx context.Context
	s.done, e = c.run(ctx, m, n, r.MaxTokens, func(ctx context.Context) (*Usage, error) {
		callCtx = ctx
		var e error
		s.Stream, e = p.Stream(ctx, r)
		if e != nil && s.Stream != nil {
			_ = s.Stream.Close()
			s.Stream = nil
			return nil, errors.Join(ErrAmbiguous, e)
		}
		if s.Stream == nil && e == nil {
			e = ErrProvider
		}
		return attemptResult(&s.usage, false, e)
	}, true)
	if e != nil {
		return nil, e
	}
	context.AfterFunc(callCtx, func() { s.end(callCtx.Err()) })
	return s, nil
}
func (s *managed) end(e error) (err error) {
	s.once.Do(func() {
		err = s.Stream.Close()
		s.mu.Lock()
		u := s.usage
		s.mu.Unlock()
		if reporter, ok := s.Stream.(interface{ ReportedUsage() Usage }); ok {
			if actual := reporter.ReportedUsage(); actual != (Usage{}) {
				u = actual
			}
		}
		if u == (Usage{}) {
			s.done(nil, e)
		} else {
			s.done(&u, e)
		}
	})
	return
}
func (s *managed) Close() error { return s.end(context.Canceled) }
func (s *managed) Recv() (Event, error) {
	v, e := s.Stream.Recv()
	v.Source = s.source
	if e == nil && v.Kind == Finish {
		e = FinishError(v.FinishReason)
	}
	if e == nil && v.Kind == ToolCallDelta && v.Call == nil {
		e = ErrProvider
	}
	s.left -= len(v.Text)
	if v.Call != nil {
		s.left -= len(v.Call.Arguments) + len(v.Call.Name) + len(v.Call.ID)
	}
	if s.left < 0 {
		v = Event{Kind: Error, Source: s.source}
		e = ErrTruncated
	}
	if e == nil && v.Call != nil {
		a := v.Call
		if v.Kind != ToolCallDelta || a.ID == "" || v.Text != "" || s.ids[a.ID] {
			e = ErrProvider
		} else if schema, ok := s.tools[a.Name]; !ok || schema.Validate(a.Arguments) != nil {
			e = ErrStructured
		} else {
			s.ids[a.ID] = true
		}
	}
	if v.Kind == UsageEvent {
		s.mu.Lock()
		s.usage = v.Usage
		s.mu.Unlock()
	}
	if e != nil && !errors.Is(e, io.EOF) {
		v = Event{Kind: Error, Source: s.source, RequestID: v.RequestID}
	}
	if e != nil || v.Kind == Finish {
		s.end(e)
	}
	return v, e
}

// WithoutRetries shares the same concurrency limit and providers while
// restricting each operation to a single provider attempt.
func (c *Client) WithoutRetries() *Client {
	copy := *c
	copy.cfg.Retries = 0
	return &copy
}
