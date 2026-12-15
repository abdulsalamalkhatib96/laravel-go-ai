package ai_test

import (
	"context"
	"errors"
	"math"
	"testing"

	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/aitest"
)

func TestPartialResponseSettlesOnceWithoutReplay(t *testing.T) {
	count := int64(7)
	p := &aitest.Scripted{Caps: ai.Capabilities{Text: true}, Steps: []aitest.Step{
		{Response: ai.Response{Usage: ai.Usage{Output: &count}, Parts: []ai.Part{{Text: "partial"}}}, Err: &ai.Failure{Kind: ai.ErrTransient}},
		{Response: ai.Response{Parts: []ai.Part{{Text: "second call"}}}},
	}}
	calls := 0
	var used *ai.Usage
	c, e := ai.New(ai.Config{Retries: 1, Reserve: func(context.Context, ai.ModelRef, int, int) (func(*ai.Usage), error) {
		calls++
		return func(u *ai.Usage) { used = u }, nil
	}}, ai.ProviderRegistration{Name: model.Provider, Provider: p})
	if e != nil {
		t.Fatal(e)
	}
	out, e := c.GenerateWithFallback(t.Context(), model, ai.ModelRef{Provider: model.Provider, Model: "alt"}, ai.Prompt("demo"), func(context.Context, ai.ModelRef, ai.ModelRef) bool { t.Fatal("unexpected fallback"); return false })
	if !errors.Is(e, ai.ErrAmbiguous) || !errors.Is(e, ai.ErrTransient) || len(out.Parts) != 0 || calls != 1 || used == nil || used.Output == nil || *used.Output != 7 {
		t.Fatal("partial generation was replayed or billed incorrectly")
	}
}
func TestInvalidOutputDiscarded(t *testing.T) {
	c := client(t, "openai", fixture(good), ai.Config{MaxOutputBytes: 1})
	if out, e := c.Generate(t.Context(), model, ai.Prompt("x")); !errors.Is(e, ai.ErrTruncated) || len(out.Parts) != 0 {
		t.Error("rejected output escaped")
	}
	p := vectorProvider{&aitest.Scripted{Caps: ai.Capabilities{Embeddings: true}}, 2}
	c, e := ai.New(ai.Config{}, ai.ProviderRegistration{Name: model.Provider, Provider: p})
	if e != nil {
		t.Fatal(e)
	}
	if out, e := c.Embed(t.Context(), model, ai.EmbeddingRequest{Input: []string{"x"}, Dimensions: 3}); !errors.Is(e, ai.ErrProvider) || len(out.Vectors) != 0 {
		t.Error("wrong dimension returned")
	}
}
func TestEstimateOverflow(t *testing.T) {
	n := int64(20_000_000)
	u := ai.Usage{Input: &n, Output: &n}
	if _, ok := u.Estimate(ai.Price{Currency: "USD", Date: "2026-12-15", InputPerMillion: math.MaxFloat64}); ok {
		t.Fatal("non-finite estimate reported as known")
	}
}

type erroredStream struct{ closed int }

func (s *erroredStream) Recv() (ai.Event, error) { return ai.Event{}, ai.ErrProvider }
func (s *erroredStream) Close() error            { s.closed++; return nil }

type partialStreamProvider struct {
	*aitest.Scripted
	stream *erroredStream
}

func (p partialStreamProvider) Stream(context.Context, ai.Request) (ai.Stream, error) {
	return p.stream, &ai.Failure{Kind: ai.ErrTransient}
}
func TestPartialStreamIsClosedOnce(t *testing.T) {
	p := partialStreamProvider{&aitest.Scripted{Caps: ai.Capabilities{Text: true, Streaming: true}}, &erroredStream{}}
	c, e := ai.New(ai.Config{Retries: 1}, ai.ProviderRegistration{Name: model.Provider, Provider: p})
	if e != nil {
		t.Fatal(e)
	}
	s, e := c.Stream(t.Context(), model, ai.Prompt("x"))
	if s != nil || !errors.Is(e, ai.ErrAmbiguous) || p.stream.closed != 1 {
		t.Fatal("incomplete stream retained or replayed")
	}
}
