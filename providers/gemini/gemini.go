// Package gemini implements Gemini Developer API text and batch embeddings.
package gemini

import (
	"context"
	"encoding/json"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/internal/wire"
	"net/http"
)

type Config = wire.Config
type M = wire.M
type Adapter struct{ httpClient *wire.Client }

func New(c Config) (*Adapter, error) {
	w, e := wire.New(c, "https://generativelanguage.googleapis.com/v1beta", "X-Goog-Api-Key", "", http.Header{}, ai.Capabilities{Streaming: true, Structured: true, Embeddings: true})
	if e != nil {
		return nil, e
	}
	return &Adapter{w}, nil
}
func body(r ai.Request) M {
	cfg := M{"maxOutputTokens": r.MaxTokens}
	if r.Schema != nil {
		cfg["responseMimeType"] = "application/json"
		cfg["responseJsonSchema"] = r.Schema
	}
	b := M{"generationConfig": cfg}
	var msgs []M
	for _, m := range r.Messages {
		var parts []M
		for _, p := range m.Parts {
			parts = append(parts, M{"text": p.Text})
		}
		if m.Role == ai.System {
			b["systemInstruction"] = M{"parts": parts}
			continue
		}
		role := string(m.Role)
		if m.Role == ai.Assistant {
			role = "model"
		}
		msgs = append(msgs, M{"role": role, "parts": parts})
	}
	b["contents"] = msgs
	return b
}

type reply struct {
	ModelVersion, ResponseID string
	PromptFeedback           struct{ BlockReason string }
	Candidates               []struct {
		FinishReason string
		Content      struct {
			Parts []struct {
				Text    string
				Thought bool
			}
		}
	}
	UsageMetadata *struct{ PromptTokenCount, CandidatesTokenCount, CachedContentTokenCount, ThoughtsTokenCount *int64 }
}

func (x reply) response() (ai.Response, error) {
	o := ai.Response{Model: x.ModelVersion, RequestID: x.ResponseID}
	if u := x.UsageMetadata; u != nil {
		o.Usage = ai.Usage{Input: u.PromptTokenCount, Output: u.CandidatesTokenCount, Cached: u.CachedContentTokenCount, Reasoning: u.ThoughtsTokenCount}
	}
	if x.PromptFeedback.BlockReason != "" {
		return o, ai.ErrRefused
	}
	if len(x.Candidates) != 1 {
		return o, ai.ErrProvider
	}
	c := x.Candidates[0]
	o.FinishReason = c.FinishReason

	for _, p := range c.Content.Parts {
		if p.Thought || p.Text == "" {
			return o, ai.ErrUnsupported
		}
		o.Parts = append(o.Parts, ai.Part{Text: p.Text})
	}
	if e := ai.FinishError(c.FinishReason); e != nil {
		return o, e
	}
	if c.FinishReason != "" && c.FinishReason != "STOP" {
		return o, ai.ErrProvider
	}
	return o, nil
}
func (a *Adapter) Generate(ctx context.Context, r ai.Request) (ai.Response, error) {
	var x reply
	id, e := a.httpClient.JSON(ctx, r.Model, "/models/"+r.Model+":generateContent", body(r), &x)
	if e != nil {
		return ai.Response{}, e
	}
	o, e := x.response()
	if id != "" {
		o.RequestID = id
	}
	if e == nil && o.FinishReason == "" {
		e = ai.ErrAmbiguous
	}
	return o, e
}
func (a *Adapter) Stream(ctx context.Context, r ai.Request) (ai.Stream, error) {
	res, e := a.httpClient.Post(ctx, r.Model, "/models/"+r.Model+":streamGenerateContent?alt=sse", body(r))
	if e != nil {
		return nil, e
	}
	return wire.SSE(ctx, res, func(data string) ([]ai.Event, error) {
		var x reply
		if json.Unmarshal([]byte(data), &x) != nil {
			return nil, ai.ErrProvider
		}
		o, e := x.response()
		if e != nil {
			return nil, e
		}
		return wire.Events(o, x.UsageMetadata != nil), nil
	}), nil
}
func (a *Adapter) Embed(ctx context.Context, r ai.EmbeddingRequest) (ai.EmbeddingResponse, error) {
	var requests []M
	for _, s := range r.Input {
		v := M{"model": "models/" + r.Model, "content": M{"parts": []M{{"text": s}}}}
		if r.Dimensions > 0 {
			v["outputDimensionality"] = r.Dimensions
		}
		requests = append(requests, v)
	}
	var x struct{ Embeddings []struct{ Values []float32 } }
	_, e := a.httpClient.JSON(ctx, r.Model, "/models/"+r.Model+":batchEmbedContents", M{"requests": requests}, &x)
	o := ai.EmbeddingResponse{Model: r.Model}
	if e != nil {
		return o, e
	}
	for _, v := range x.Embeddings {
		o.Vectors = append(o.Vectors, v.Values)
	}
	return o, nil
}

func (a *Adapter) Capabilities(model string) ai.Capabilities { return a.httpClient.Capabilities(model) }
func (a *Adapter) Raw(ctx context.Context, model string, b json.RawMessage) (json.RawMessage, error) {
	return a.httpClient.Raw(ctx, model, "/models/"+model+":generateContent", false, b)
}
