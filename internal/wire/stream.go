package wire

import (
	"bufio"
	"context"
	"errors"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"io"
	"net/http"
	"strings"
	"sync"
)

// AwaitUsage asks the stream to inspect at most one more SSE frame for
// a usage trailer. The original failure remains terminal.
type AwaitUsage struct{ Cause error }

func (e *AwaitUsage) Error() string { return e.Cause.Error() }
func (e *AwaitUsage) Unwrap() error { return e.Cause }

type Decoder func(string) ([]ai.Event, error)
type stream struct {
	counters
	ctx      context.Context
	body     io.ReadCloser
	scan     *bufio.Scanner
	decode   Decoder
	queue    []ai.Event
	id       string
	finished bool
	once     sync.Once
}

func SSE(ctx context.Context, r *http.Response, decode Decoder) ai.Stream {
	sc := bufio.NewScanner(io.LimitReader(r.Body, 8<<20))
	sc.Buffer(make([]byte, 4096), 1<<20)
	return &stream{ctx: ctx, body: r.Body, scan: sc, decode: decode, id: ID(r)}
}
func (s *stream) Close() (err error) { s.once.Do(func() { err = s.body.Close() }); return }
func (s *stream) frame() (string, error) {
	var b strings.Builder
	for s.scan.Scan() {
		line := s.scan.Text()
		if line == "" {
			if b.Len() > 0 {
				return strings.TrimSuffix(b.String(), "\n"), nil
			}
			continue
		}
		if t, ok := strings.CutPrefix(line, "data:"); ok {
			b.WriteString(strings.TrimPrefix(t, " "))
			b.WriteByte('\n')
			if b.Len() > 1<<20 {
				return "", ai.ErrTruncated
			}
		}
	}
	return "", errors.Join(io.ErrUnexpectedEOF, lost(s.ctx))
}
func (s *stream) Recv() (ai.Event, error) {
	if !s.finished && s.ctx.Err() != nil {
		s.finished = true
		s.Close()
		return ai.Event{Kind: ai.Error}, lost(s.ctx)
	}
	if s.finished {
		return ai.Event{}, io.EOF
	}
	for len(s.queue) == 0 {
		data, e := s.frame()
		if e == nil {
			if strings.Contains(data, `"usage`) {
				s.capture(readUsage([]byte(data)))
			}
			s.queue, e = s.decode(data)
			if trailer, ok := e.(*AwaitUsage); ok {
				e = trailer.Cause
				if next, readErr := s.frame(); readErr == nil {
					s.capture(readUsage([]byte(next)))
				} else {
					e = errors.Join(e, readErr)
				}
			}
		}
		if e != nil {
			s.finished = true
			s.Close()
			return ai.Event{Kind: ai.Error, RequestID: s.id}, e
		}
	}
	v := s.queue[0]
	s.queue = s.queue[1:]
	if s.id != "" {
		v.RequestID = s.id
	}
	if v.Kind == ai.Finish {
		s.finished = true
		s.Close()
		if e := ai.FinishError(v.FinishReason); e != nil {
			v.Kind = ai.Error
			return v, e
		}
	}
	return v, nil
}
func Events(r ai.Response, usage bool) []ai.Event {
	var events []ai.Event
	for _, p := range r.Parts {
		v := ai.Event{Model: r.Model, Kind: ai.TextDelta, Text: p.Text}
		if p.Call != nil {
			v.Kind = ai.ToolCallDelta
			v.Call = p.Call
		}
		events = append(events, v)
	}
	if usage {
		events = append(events, ai.Event{Kind: ai.UsageEvent, Usage: r.Usage, Model: r.Model})
	}
	if r.FinishReason != "" {
		events = append(events, ai.Event{Kind: ai.Finish, FinishReason: r.FinishReason, Model: r.Model})
	}
	for i := range events {
		events[i].RequestID = r.RequestID
	}
	return events
}
