package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/aitest"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/tools"
)

func TestOverloadAfterOutput(t *testing.T) {
	for _, code := range []int{429, 503} {
		for _, op := range []string{"generate", "stream", "embed"} {
			var hits atomic.Int32
			var settlements []*ai.Usage
			c := client(t, "openai", func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(code)
				fmt.Fprint(w, `{"choices":[{"message":{"content":"partial"}}],"usage":{"prompt_tokens":2,"completion_tokens":7}}`)
			}, ai.Config{Retries: 1, Reserve: func(context.Context, ai.ModelRef, int, int) (func(*ai.Usage), error) {
				return func(u *ai.Usage) { settlements = append(settlements, u) }, nil
			}})
			var err error
			switch op {
			case "generate":
				var out ai.Response
				out, err = c.GenerateWithFallback(t.Context(), model, ai.ModelRef{Provider: "test", Model: "other"}, ai.Prompt("hello"), func(context.Context, ai.ModelRef, ai.ModelRef) bool { t.Error("unexpected fallback"); return false })
				if out.Text() != "" || out.Usage.Input == nil {
					t.Error("reported usage missing or leaked output")
				}
			case "stream":
				_, err = c.Stream(t.Context(), model, ai.Prompt("x"))
			case "embed":
				_, err = c.Embed(t.Context(), model, ai.EmbeddingRequest{Input: []string{"x"}})
			}
			if !errors.Is(err, ai.ErrAmbiguous) || hits.Load() != 1 || len(settlements) != 1 || settlements[0] == nil || settlements[0].Output == nil || *settlements[0].Output != 7 {
				t.Errorf("%s %d replay or lost accounting: %v", op, code, err)
			}
		}
	}
}

func TestUsageBeforeTerminalError(t *testing.T) {
	for _, tc := range []struct {
		kind, body string
		stream     bool
		max        int
	}{
		{"gemini", `{"promptFeedback":{"blockReason":"SAFETY"},"usageMetadata":{"promptTokenCount":3}}`, false, 0},
		{"openai", `{"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":5}}`, false, 0},
		{"gemini", `data: {"candidates":[{"finishReason":"MAX_TOKENS"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":5}}`, true, 0},
		{"gemini", `data: {"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":5}}`, true, 1},
		{"anthropic", `data: {"type":"message_start","message":{"usage":{"input_tokens":3}}}`, true, 0},
	} {
		var got *ai.Usage
		count := 0
		c := client(t, tc.kind, fixture(tc.body+"\n\n"), ai.Config{MaxOutputBytes: tc.max, Reserve: func(context.Context, ai.ModelRef, int, int) (func(*ai.Usage), error) {
			return func(u *ai.Usage) { count++; got = u }, nil
		}})
		var err error
		if tc.stream {
			var s ai.Stream
			s, err = c.Stream(t.Context(), model, ai.Prompt("x"))
			if err != nil {
				t.Fatal(err)
			}
			for err == nil {
				_, err = s.Recv()
			}
			s.Close()
		} else {
			_, err = c.Generate(t.Context(), model, ai.Prompt("x"))
		}
		if err == nil || count != 1 || got == nil || got.Input == nil || *got.Input != 3 {
			t.Errorf("%s stream=%t: usage lost on %v", tc.kind, tc.stream, err)
		}
	}
}

func TestCanceledToolAndTruncatedAgent(t *testing.T) {
	r := registry(t, tools.Write, true, func(_ context.Context, _ tools.Principal, _ string, b json.RawMessage) (json.RawMessage, error) {
		return b, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := r.Execute(ctx, who, call("1")); !errors.Is(e, context.Canceled) {
		t.Error(e)
	}
	if _, e := r.Execute(t.Context(), who, call("2")); e != nil {
		t.Error("premature claim", e)
	}
	a := agent(t, r)
	a.Client = client(t, "openai", fixture(`{"choices":[{"message":{"content":"ok"},"finish_reason":"length"}],"usage":{"prompt_tokens":3,"completion_tokens":128}}`), ai.Config{})
	o, e := a.Run(t.Context(), who, "sample")
	if !errors.Is(e, ai.ErrTruncated) || o.Tokens != 131 {
		t.Errorf("got %d: %v", o.Tokens, e)
	}
}
func TestStreamContract(t *testing.T) {
	v := call("k")
	event := ai.Event{Kind: ai.ToolCallDelta, Call: &v}
	for _, tc := range []struct {
		events []ai.Event
		want   error
	}{
		{[]ai.Event{event, event}, ai.ErrProvider},
		{[]ai.Event{{Kind: ai.Finish, FinishReason: "length"}}, ai.ErrTruncated},
	} {
		p := &aitest.Scripted{Caps: ai.Capabilities{Text: true, Streaming: true, Tools: true}, Steps: []aitest.Step{{Events: tc.events}}}
		c, e := ai.New(ai.Config{}, ai.ProviderRegistration{Name: model.Provider, Provider: p})
		if e != nil {
			t.Fatal(e)
		}
		req := ai.Prompt("demo")
		req.Tools = []ai.Definition{{Name: v.Name, Input: ai.Schema(schema)}}
		s, e := c.Stream(t.Context(), model, req)
		if e != nil {
			t.Fatal(e)
		}
		for range tc.events {
			_, e = s.Recv()
			if e != nil {
				break
			}
		}
		s.Close()
		if !errors.Is(e, tc.want) {
			t.Errorf("stream expected %v got %v", tc.want, e)
		}
	}
}

func TestTruncatedUsageTrailer(t *testing.T) {
	body := `data: {"choices":[{"delta":{},"finish_reason":"length"}]}

data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":5}}

data: [DONE]

`
	var got *ai.Usage
	c := client(t, "openai", fixture(body), ai.Config{Reserve: func(context.Context, ai.ModelRef, int, int) (func(*ai.Usage), error) {
		return func(u *ai.Usage) { got = u }, nil
	}})
	s, e := c.Stream(t.Context(), model, ai.Prompt("x"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for e == nil {
		_, e = s.Recv()
	}
	if !errors.Is(e, ai.ErrTruncated) || got == nil || got.Output == nil || *got.Output != 5 {
		t.Fatal("missing usage trailer", e)
	}
}
func TestRejectionEnvelope(t *testing.T) {
	var hits atomic.Int32
	c := client(t, "anthropic", func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(429)
			fmt.Fprint(w, `{"type":"error","error":{"type":"rate_limit_error","message":"Slow down"},"request_id":"req_example"}`)
			return
		}
		fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
	}, ai.Config{Retries: 1})
	if _, err := c.Generate(t.Context(), model, ai.Prompt("x")); err != nil || hits.Load() != 2 {
		t.Error("explicit rejection not retried", err)
	}
}
func TestAgentOverBudgetOnFailure(t *testing.T) {
	a := agent(t, registry(t, tools.Read, true, func(context.Context, tools.Principal, string, json.RawMessage) (json.RawMessage, error) {
		return nil, nil
	}))
	a.Client = client(t, "openai", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		fmt.Fprint(w, `{"usage":{"prompt_tokens":2050,"completion_tokens":7}}`)
	}, ai.Config{})
	o, e := a.Run(t.Context(), who, "x")
	if !errors.Is(e, ai.ErrBudget) || !errors.Is(e, ai.ErrAmbiguous) || !errors.Is(e, ai.ErrTransient) || o.Tokens != 2057 {
		t.Errorf("%v, charged %d", e, o.Tokens)
	}
}
func TestCancelDuringOverload(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := client(t, "openai", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":`)
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	}, ai.Config{Retries: 1})
	if _, err := c.Stream(ctx, model, ai.Prompt("x")); !errors.Is(err, context.Canceled) || !errors.Is(err, ai.ErrAmbiguous) {
		t.Error("cancellation dropped", err)
	}
}
