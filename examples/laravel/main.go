// Registers POST /api/ask. Run without credentials for an offline request.
// Set DEMO_TOKEN, OPENAI_API_KEY and OPENAI_MODEL to serve on loopback.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/aitest"
	integration "github.com/abdulsalamalkhatib96/laravel-go-ai/laravel"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/providers/openai"
	"go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"time"
)

type route struct {
	token  string
	model  ai.ModelRef
	mu     sync.Mutex
	window time.Time
	count  int
}

func (h *route) Register(reg *laravel.Registrar) error {
	reg.API(func(r *routing.Router, _ *config.Config) { r.Handle("POST /ask", h) })
	return nil
}
func (h *route) allow() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if time.Since(h.window) >= time.Minute {
		h.window = time.Now()
		h.count = 0
	}
	if h.count >= 5 {
		return false
	}
	h.count++
	return true
}
func (h *route) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.token)) != 1 {
		w.WriteHeader(401)
		return
	}
	if !h.allow() {
		w.WriteHeader(429)
		return
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	s := ai.Schema(`{"type":"object","properties":{"prompt":{"type":"string"}},"required":["prompt"],"additionalProperties":false}`)
	var q struct{ Prompt string }
	if e != nil || s.Validate(b) != nil || json.Unmarshal(b, &q) != nil || strings.TrimSpace(q.Prompt) == "" {
		w.WriteHeader(400)
		return
	}
	c := integration.From(r.Context())
	req := ai.Prompt(q.Prompt)
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Accept") == "text/event-stream" {
		stream, e := c.Stream(r.Context(), h.model, req)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		defer stream.Close()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Accel-Buffering", "no")
		for {
			v, e := stream.Recv()
			if e != nil {
				v = ai.Event{Kind: ai.Error}
			}
			data, _ := json.Marshal(v)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			if http.NewResponseController(w).Flush() != nil || v.Kind == ai.Finish || e != nil {
				return
			}
		}
	}
	req.Schema = ai.Schema(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`)
	out, e := c.Generate(r.Context(), h.model, req)
	if e != nil {
		w.WriteHeader(502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, out.Text())
}
func application(p ai.Provider, name, token string) (*laravel.App, error) {
	c, e := ai.New(ai.Config{Timeout: 20 * time.Second}, ai.ProviderRegistration{Name: "chat", Provider: p})
	if e != nil {
		return nil, e
	}
	return laravel.New(laravel.Options{Packages: []laravel.Package{integration.Package{Client: c}, &route{model: ai.ModelRef{Provider: "chat", Model: name}, token: token}}})
}
func demo() ai.Provider {
	return &aitest.Scripted{Caps: ai.Capabilities{Text: true, Structured: true, Streaming: true}, Steps: []aitest.Step{{Response: ai.Response{Parts: []ai.Part{{Text: `{"answer":"hello"}`}}, FinishReason: "stop"}}, {Events: []ai.Event{{Kind: ai.TextDelta, Text: "hello"}, {Kind: ai.Finish, FinishReason: "stop"}}}}}
}
func main() {
	token, name := os.Getenv("DEMO_TOKEN"), os.Getenv("OPENAI_MODEL")
	var p ai.Provider = demo()
	if token != "" {
		if len(token) < 24 {
			panic("use a long random demo token")
		}
		var e error
		p, e = openai.New(openai.Config{Key: os.Getenv("OPENAI_API_KEY"), Models: map[string]ai.Capabilities{name: {Text: true, Streaming: true, Structured: true}}})
		if e != nil {
			panic(e)
		}
	} else {
		name = "fixture"
	}
	app, e := application(p, name, first(token, "offline"))
	if e != nil {
		panic(e)
	}
	defer app.Close()
	if token == "" {
		req := httptest.NewRequestWithContext(context.Background(), "POST", "http://localhost/api/ask", strings.NewReader(`{"prompt":"hello"}`))
		req.Header.Set("Authorization", "Bearer offline")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != 200 {
			panic(w.Code)
		}
		fmt.Println(w.Body.String())
		return
	}
	srv := http.Server{Addr: "127.0.0.1:8080", Handler: app, ReadTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute}
	if e = srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		panic(e)
	}
}
func first(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
