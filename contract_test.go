package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/providers/anthropic"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/providers/gemini"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/providers/openai"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const schema = `{"type":"object","additionalProperties":false,"properties":{"id":{"type":"integer"}},"required":["id"]}`
const good = `{"model":"version","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`
const partial = "data: " + `{"choices":[{"delta":{"content":"ok"}}]}` + "\n\n"

var model = ai.ModelRef{Provider: "test", Model: "m"}

func client(t testing.TB, kind string, h http.HandlerFunc, cfg ai.Config) *ai.Client {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	conf := openai.Config{Endpoint: srv.URL, Key: "fixture", Transport: srv.Client().Transport, Models: map[string]ai.Capabilities{"m": {Text: true, Streaming: true, Structured: true, Embeddings: kind != "anthropic", Tools: kind != "gemini"}}}
	var p ai.Provider
	var e error
	switch kind {
	case "anthropic":
		p, e = anthropic.New(conf)
	case "gemini":
		p, e = gemini.New(conf)
	default:
		p, e = openai.New(conf)
	}
	if e != nil {
		t.Fatal(e)
	}
	c, e := ai.New(cfg, ai.ProviderRegistration{Name: "test", Provider: p})
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func fixture(s string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, s) }
}
func TestContracts(t *testing.T) {
	for _, v := range []struct{ kind, path, key, header, body, sse string }{
		{"openai", "/chat/completions", "messages", "Authorization", good, partial + "data: " + `{"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\ndata: " + `{"choices":[],"usage":{"prompt_tokens":2,"completion_tokens":1}}` + "\n\ndata: [DONE]\n\n"},
		{"anthropic", "/messages", "messages", "X-Api-Key", `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":1}}`, `data: {"type":"message_start","message":{"usage":{"input_tokens":2}}}

data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}

data: {"type":"content_block_stop","index":0}

data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}

data: {"type":"message_stop"}

`},
		{"gemini", "/models/m:generateContent", "contents", "X-Goog-Api-Key", `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":1}}`, `data: {"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":1}}

`},
	} {
		t.Run(v.kind, func(t *testing.T) {
			c := client(t, v.kind, func(w http.ResponseWriter, r *http.Request) {
				var b map[string]any
				if json.NewDecoder(r.Body).Decode(&b) != nil || b[v.key] == nil || r.Header.Get(v.header) == "" || r.Method != "POST" {
					t.Error("invalid request")
				}
				w.Header().Set("X-Request-ID", "trace")
				if b["stream"] == true || r.URL.Query().Get("alt") == "sse" {
					fmt.Fprint(w, v.sse)
				} else {
					if r.URL.Path != v.path {
						t.Error(r.URL.Path)
					}
					fmt.Fprint(w, v.body)
				}
			}, ai.Config{})
			r, e := c.Generate(t.Context(), model, ai.Prompt("hello"))
			if e != nil || r.RequestID != "trace" || r.Text() != "ok" || r.Usage.Input == nil || *r.Usage.Input != 2 {
				t.Fatal(r, e)
			}
			s, e := c.Stream(t.Context(), model, ai.Prompt("hello"))
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			for _, k := range []ai.Kind{ai.TextDelta, ai.UsageEvent, ai.Finish} {
				v, e := s.Recv()
				if e != nil || v.Kind != k || k == ai.TextDelta && v.Text != "ok" {
					t.Fatal(v, e)
				}
			}
			if _, e = s.Recv(); e != io.EOF {
				t.Fatal(e)
			}
		})
	}
}
func TestStreamFailures(t *testing.T) {
	for _, data := range []string{partial, partial + "data: {bad}\n\n", partial + "data: [DONE]\n\n"} {
		var n atomic.Int32
		c := client(t, "", func(w http.ResponseWriter, r *http.Request) { n.Add(1); fmt.Fprint(w, data) }, ai.Config{Retries: 2})
		s, e := c.Stream(t.Context(), model, ai.Prompt("hi"))
		if e != nil {
			t.Fatal(e)
		}
		v, e := s.Recv()
		if v.Text != "ok" || e != nil {
			t.Fatal(e)
		}
		if _, e = s.Recv(); e == nil || e == io.EOF || n.Load() != 1 {
			t.Fatal(e)
		}
	}
}
func TestCancel(t *testing.T) {
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := client(t, "", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, partial)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(done)
	}, ai.Config{})
	s, e := c.Stream(ctx, model, ai.Prompt("hi"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Recv(); e != nil {
		t.Fatal(e)
	}
	cancel()
	if _, e = s.Recv(); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("connection retained")
	}
}
func TestErrors(t *testing.T) {
	for _, v := range []struct {
		kind, data string
		want       error
	}{
		{"", `{"choices":[{"message":{"refusal":"no"},"finish_reason":"stop"}]}`, ai.ErrRefused},
		{"anthropic", `{"stop_reason":"refusal"}`, ai.ErrRefused},
		{"gemini", `{"promptFeedback":{"blockReason":"SAFETY"}}`, ai.ErrRefused},
		{"", `{"choices":[{"message":{"content":"x"},"finish_reason":"length"}]}`, ai.ErrTruncated},
		{"", `{"choices":[{"message":{"tool_calls":[{"id":"i","function":{"name":"x","arguments":"bad"}}]},"finish_reason":"tool_calls"}]}`, ai.ErrStructured},
	} {
		c := client(t, v.kind, fixture(v.data), ai.Config{})
		_, e := c.Generate(t.Context(), model, ai.Prompt("hi"))
		if !errors.Is(e, v.want) {
			t.Fatal(e, v.want)
		}
	}
}
func TestRetry(t *testing.T) {
	var n, reserved, settled atomic.Int32
	c := client(t, "", func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, good)
	}, ai.Config{Retries: 1, Reserve: func(context.Context, ai.ModelRef, int, int) (func(*ai.Usage), error) {
		reserved.Add(1)
		return func(*ai.Usage) { settled.Add(1) }, nil
	}})
	if _, e := c.Generate(t.Context(), model, ai.Prompt("x")); e != nil || reserved.Load() != 2 || settled.Load() != 2 {
		t.Fatal(e)
	}
	c = client(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3")
		http.Error(w, "fixture", 429)
	}, ai.Config{})
	_, e := c.Generate(t.Context(), model, ai.Prompt("x"))
	var f *ai.Failure
	if !errors.As(e, &f) || f.RetryAfter != 3*time.Second || strings.Contains(e.Error(), "fixture") {
		t.Fatal(e)
	}
}
func TestEmbed(t *testing.T) {
	for _, kind := range []string{"openai", "gemini"} {
		data := `{"data":[{"index":1,"embedding":[2,3]},{"index":0,"embedding":[1,2]}]}`
		if kind == "gemini" {
			data = `{"embeddings":[{"values":[1,2]},{"values":[2,3]}]}`
		}
		c := client(t, kind, fixture(data), ai.Config{})
		req := ai.EmbeddingRequest{Input: []string{"x", "y"}, Dimensions: 2}
		v, e := c.Embed(t.Context(), model, req)
		if e != nil || v.Vectors[0][0] != 1 {
			t.Fatal(v, e)
		}
		req.Dimensions = 3
		if _, e = c.Embed(t.Context(), model, req); !errors.Is(e, ai.ErrProvider) {
			t.Fatal(e)
		}
	}
}
func TestSchema(t *testing.T) {
	s := ai.Schema(schema)
	for _, bad := range []string{`{"id":1,"id":2}`, `{"id":1,"x":2}`, `{"id":9007199254740992}`, `{"id":1.5}`, "{}", "{}{}", strings.Repeat("[", 40) + strings.Repeat("]", 40)} {
		if s.Validate([]byte(bad)) == nil {
			t.Fatal(bad)
		}
	}
	if ai.Schema(`{"type":"object"}`).Check() == nil {
		t.Fatal("unknown schema accepted")
	}
	v, e := ai.DecodeStructured[struct{ ID int }](ai.Response{Parts: []ai.Part{{Text: `{"id":1}`}}}, s)
	if e != nil || v.ID != 1 {
		t.Fatal(e)
	}
	if _, ok := (ai.Usage{}).Estimate(ai.Price{}); ok {
		t.Fatal("unknown price")
	}
}
func TestPreflight(t *testing.T) {
	c := client(t, "gemini", func(http.ResponseWriter, *http.Request) { t.Error("unexpected call") }, ai.Config{})
	if _, e := c.Generate(t.Context(), ai.ModelRef{Provider: "test", Model: "other"}, ai.Prompt("x")); e != ai.ErrUnsupported {
		t.Fatal(e)
	}
	r := ai.Prompt("x")
	r.Tools = []ai.Definition{{Name: "x", Input: ai.Schema(schema)}}
	if _, e := c.Generate(t.Context(), model, r); e != ai.ErrUnsupported {
		t.Fatal(e)
	}
	if _, e := openai.New(openai.Config{Key: "fixture", Endpoint: "http://example.invalid"}); e != ai.ErrAuth {
		t.Fatal(e)
	}
}
func FuzzToolJSON(f *testing.F) {
	f.Add([]byte(`{"id":1}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if ai.Schema(schema).Validate(b) == nil && !json.Valid(b) {
			t.Fail()
		}
	})
}
func BenchmarkLocalGenerate(b *testing.B) {
	c := client(b, "", fixture(good), ai.Config{})
	r := ai.Prompt("hello")
	b.ResetTimer()
	for b.Loop() {
		if _, e := c.Generate(b.Context(), model, r); e != nil {
			b.Fatal(e)
		}
	}
}
func TestLive(t *testing.T) {
	if os.Getenv("AI_LIVE") != "1" {
		t.Skip("opt-in only")
	}
	for _, kind := range []string{"OPENAI", "ANTHROPIC", "GEMINI"} {
		t.Run(kind, func(t *testing.T) {
			name := os.Getenv(kind + "_MODEL")
			cfg := openai.Config{Key: os.Getenv(kind + "_API_KEY"), Models: map[string]ai.Capabilities{name: {Text: true}}}
			var p ai.Provider
			var e error
			switch kind {
			case "OPENAI":
				p, e = openai.New(cfg)
			case "ANTHROPIC":
				p, e = anthropic.New(cfg)
			case "GEMINI":
				p, e = gemini.New(cfg)
			}
			if e != nil {
				t.Fatal("invalid live configuration")
			}
			c, e := ai.New(ai.Config{Retries: 0, MaxOutputTokens: 48, Timeout: 30 * time.Second}, ai.ProviderRegistration{Name: "test", Provider: p})
			if e != nil {
				t.Fatal("invalid live configuration")
			}
			start := time.Now()
			response, err := c.Generate(t.Context(), ai.ModelRef{Provider: "test", Model: name}, ai.Prompt("Reply with exactly OK and nothing else."))
			if err != nil {
				t.Fatal("provider request failed")
			}
			if strings.TrimSpace(response.Text()) != "OK" {
				t.Fatal("live response did not match the requested text")
			}
			t.Logf("provider=%s elapsed=%s exact_match=true", kind, time.Since(start))
		})
	}
}

func TestToolFragments(t *testing.T) {
	for _, kind := range []string{"openai", "anthropic"} {
		data := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"x","arguments":"{\"id\":"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
		if kind == "anthropic" {
			data = `data: {"type":"message_start","message":{"model":"test"}}

data: {"type":"content_block_start","content_block":{"type":"tool_use","id":"a","name":"x","input":{}}}

data: {"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{\"id\":1}"}}

data: {"type":"content_block_stop"}

data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}

data: {"type":"message_stop"}

`
		}
		c := client(t, kind, fixture(data), ai.Config{})
		r := ai.Prompt("x")
		r.Tools = []ai.Definition{{Name: "x", Input: ai.Schema(schema)}}
		s, e := c.Stream(t.Context(), model, r)
		if e != nil {
			t.Fatal(e)
		}
		v, e := s.Recv()
		s.Close()
		if e != nil || v.Call == nil || v.Call.ID != "a" || string(v.Call.Arguments) != `{"id":1}` {
			t.Fatal(kind, e, v)
		}
	}
}
func TestFallbackAndRaw(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		n.Add(1)
		if b["model"] == "m" {
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, good)
	}))
	defer srv.Close()
	p, e := openai.New(openai.Config{Key: "fixture", Endpoint: srv.URL, Transport: srv.Client().Transport, Models: map[string]ai.Capabilities{"m": {Text: true}, "other": {Text: true}}})
	if e != nil {
		t.Fatal(e)
	}
	c, e := ai.New(ai.Config{}, ai.ProviderRegistration{Name: "test", Provider: p})
	if e != nil {
		t.Fatal(e)
	}
	alt := ai.ModelRef{Provider: "test", Model: "other"}
	o, e := c.GenerateWithFallback(t.Context(), model, alt, ai.Prompt("hi"), func(context.Context, ai.ModelRef, ai.ModelRef) bool { return true })
	if e != nil || o.Source != alt || n.Load() != 2 {
		t.Fatal(o, e)
	}
	if _, e = p.Raw(t.Context(), "other", []byte(`{"Model":"m"}`)); e != ai.ErrInvalid {
		t.Fatal(e)
	}
	if _, e = p.Raw(t.Context(), "other", []byte("{}")); e != nil || n.Load() != 3 {
		t.Fatal(e)
	}
}
func TestStructuredContracts(t *testing.T) {
	for _, v := range []struct{ kind, field, reply string }{
		{"openai", "response_format", `{"choices":[{"message":{"content":"{\"id\":1}"},"finish_reason":"stop"}]}`},
		{"anthropic", "output_config", `{"content":[{"type":"text","text":"{\"id\":1}"}],"stop_reason":"end_turn"}`},
		{"gemini", "generationConfig", `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"id\":1}"}]}}]}`},
	} {
		c := client(t, v.kind, func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body[v.field] == nil {
				t.Error("missing schema")
			}
			fmt.Fprint(w, v.reply)
		}, ai.Config{})
		req := ai.Prompt("x")
		req.Schema = ai.Schema(schema)
		out, e := c.Generate(t.Context(), model, req)
		if e != nil || out.Text() != `{"id":1}` {
			t.Fatal(v.kind, e)
		}
	}
}
