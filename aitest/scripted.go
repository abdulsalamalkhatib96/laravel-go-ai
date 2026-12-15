// Package aitest provides a concurrency-safe scripted provider.
package aitest

import (
	"context"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"io"
	"sync"
)

type Step struct {
	Response ai.Response
	Events   []ai.Event
	Err      error
}
type Scripted struct {
	Caps  ai.Capabilities
	Steps []Step
	mu    sync.Mutex
}

func (s *Scripted) Capabilities(string) ai.Capabilities { return s.Caps }
func (s *Scripted) next(ctx context.Context) Step {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return Step{Err: ctx.Err()}
	}
	if len(s.Steps) == 0 {
		return Step{Err: ai.ErrProvider}
	}
	v := s.Steps[0]
	s.Steps = s.Steps[1:]
	return v
}
func (s *Scripted) Generate(ctx context.Context, _ ai.Request) (ai.Response, error) {
	v := s.next(ctx)
	return v.Response, v.Err
}
func (s *Scripted) Stream(ctx context.Context, _ ai.Request) (ai.Stream, error) {
	v := s.next(ctx)
	if len(v.Events) == 0 && v.Err != nil {
		return nil, v.Err
	}
	return &stream{ctx: ctx, step: v}, nil
}

type stream struct {
	ctx    context.Context
	mu     sync.Mutex
	step   Step
	closed bool
}

func (s *stream) Close() error { s.mu.Lock(); defer s.mu.Unlock(); s.closed = true; return nil }
func (s *stream) Recv() (ai.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ai.Event{}, io.EOF
	}
	if s.ctx.Err() != nil {
		return ai.Event{}, s.ctx.Err()
	}
	if len(s.step.Events) == 0 {
		if s.step.Err != nil {
			return ai.Event{}, s.step.Err
		}
		return ai.Event{}, io.ErrUnexpectedEOF
	}
	v := s.step.Events[0]
	s.step.Events = s.step.Events[1:]
	return v, nil
}
