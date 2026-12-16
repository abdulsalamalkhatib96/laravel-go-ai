// Package openai implements Chat Completions and float embeddings.
package openai

import (
	"context"
	"encoding/json"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/internal/wire"
	"net/http"
	"strings"
)

type Config = wire.Config
type M = wire.M
type Adapter struct{ httpClient *wire.Client }

func New(c Config) (*Adapter, error) {
	w, e := wire.New(c, "https://api.openai.com/v1", "Authorization", "Bearer ", http.Header{}, ai.Capabilities{Streaming: true, Tools: true, Structured: true, Embeddings: true})
	if e != nil {
		return nil, e
	}
	return &Adapter{w}, nil
}
func body(r ai.Request) M {
	var msgs, tools []M
	for _, m := range r.Messages {
		var text strings.Builder
		var calls []M
		for _, p := range m.Parts {
			if t := p.Result; t != nil {
				msgs = append(msgs, M{"role": "tool", "tool_call_id": t.ID, "content": string(t.Data)})
				continue
			}
			if a := p.Call; a != nil {
				calls = append(calls, M{"id": a.ID, "type": "function", "function": M{"name": a.Name, "arguments": string(a.Arguments)}})
			} else {
				text.WriteString(p.Text)
			}
		}
		if m.Role != ai.Tool {
			msg := M{"role": m.Role, "content": text.String()}
			if len(calls) > 0 {
				msg["tool_calls"] = calls
			}
			msgs = append(msgs, msg)
		}
	}
	b := M{"messages": msgs, "model": r.Model, "max_completion_tokens": r.MaxTokens}
	for _, t := range r.Tools {
		tools = append(tools, M{"type": "function", "function": M{"name": t.Name, "description": t.Description, "parameters": t.Input, "strict": true}})
	}
	if len(tools) > 0 {
		b["tools"] = tools
	}
	if r.Schema != nil {
		b["response_format"] = M{"type": "json_schema", "json_schema": M{"name": "result", "strict": true, "schema": r.Schema}}
	}
	return b
}

type usage struct {
	Input  *int64 `json:"prompt_tokens"`
	Output *int64 `json:"completion_tokens"`
	Prompt struct {
		Cached *int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	Completion struct {
		Reasoning *int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func (u usage) value() ai.Usage {
	return ai.Usage{Input: u.Input, Output: u.Output, Cached: u.Prompt.Cached, Reasoning: u.Completion.Reasoning}
}

type message struct {
	Content, Refusal string
	Calls            []struct {
		Index    int
		ID       string
		Function struct{ Name, Arguments string }
	} `json:"tool_calls"`
}
type reply struct {
	Model   string
	Usage   *usage
	Choices []struct {
		Message, Delta message
		Finish         string `json:"finish_reason"`
	}
}

func (a *Adapter) Generate(ctx context.Context, r ai.Request) (ai.Response, error) {
	var x reply
	id, e := a.httpClient.JSON(ctx, r.Model, "/chat/completions", body(r), &x)
	out := ai.Response{RequestID: id, Model: x.Model}
	if e != nil {
		return out, e
	}
	if x.Usage != nil {
		out.Usage = x.Usage.value()
	}
	if len(x.Choices) != 1 {
		return out, ai.ErrProvider
	}
	c := x.Choices[0]
	out.FinishReason = c.Finish

	if c.Message.Refusal != "" {
		return out, ai.ErrRefused
	}
	if c.Message.Content != "" {
		out.Parts = append(out.Parts, ai.Part{Text: c.Message.Content})
	}
	for _, t := range c.Message.Calls {
		out.Parts = append(out.Parts, ai.Part{Call: &ai.Call{ID: t.ID, Name: t.Function.Name, Arguments: json.RawMessage(t.Function.Arguments)}})
	}
	if e = ai.FinishError(c.Finish); e == nil && c.Finish != "stop" && c.Finish != "tool_calls" {
		e = ai.ErrProvider
	}
	return out, e
}
func (a *Adapter) Stream(ctx context.Context, r ai.Request) (ai.Stream, error) {
	b := body(r)
	b["stream"] = true
	b["stream_options"] = M{"include_usage": true}
	res, e := a.httpClient.Post(ctx, r.Model, "/chat/completions", b)
	if e != nil {
		return nil, e
	}
	return wire.SSE(ctx, res, decoder(r.Tools)), nil
}
func decoder(defs []ai.Definition) wire.Decoder {
	var finish, model string
	var calls []*ai.Call
	size := 0
	return func(data string) ([]ai.Event, error) {
		if data == "[DONE]" {
			if finish == "" {
				return nil, ai.ErrAmbiguous
			}
			return wire.Events(ai.Response{FinishReason: finish, Model: model}, false), nil
		}
		var x reply
		if json.Unmarshal([]byte(data), &x) != nil || len(x.Choices) > 1 || len(x.Choices) == 0 && x.Usage == nil {
			return nil, ai.ErrProvider
		}
		model = x.Model
		out := ai.Response{Model: model}
		if len(x.Choices) > 0 {
			if finish != "" {
				return nil, ai.ErrProvider
			}
			c := x.Choices[0]
			d := c.Delta
			if d.Refusal != "" {
				return nil, ai.ErrRefused
			}
			if d.Content != "" {
				out.Parts = append(out.Parts, ai.Part{Text: d.Content})
			}
			for _, t := range d.Calls {
				if t.Index < 0 || t.Index > len(calls) || t.Index >= 128 {
					return nil, ai.ErrProvider
				}
				if t.Index == len(calls) {
					calls = append(calls, &ai.Call{})
				}
				a := calls[t.Index]
				a.ID += t.ID
				a.Name += t.Function.Name
				a.Arguments = append(a.Arguments, t.Function.Arguments...)
				size += len(t.Function.Arguments) + len(t.ID) + len(t.Function.Name)
				if size > 1<<20 {
					return nil, ai.ErrTruncated
				}
			}
			finish = c.Finish
			if e := ai.FinishError(finish); e != nil {
				if x.Usage == nil {
					return nil, &wire.AwaitUsage{Cause: e}
				}
				return nil, e
			}
			if finish != "" {
				if finish != "stop" && finish != "tool_calls" {
					return nil, ai.ErrProvider
				}
				seen := map[string]bool{}
				for _, a := range calls {
					valid := false
					for _, t := range defs {
						if t.Name == a.Name && t.Input.Validate(a.Arguments) == nil {
							valid = true
						}
					}
					if !valid || a.ID == "" || seen[a.ID] {
						return nil, ai.ErrStructured
					}
					seen[a.ID] = true
					out.Parts = append(out.Parts, ai.Part{Call: a})
				}
			}
		}
		if x.Usage != nil {
			out.Usage = x.Usage.value()
		}
		return wire.Events(out, x.Usage != nil), nil
	}
}
func (a *Adapter) Embed(ctx context.Context, r ai.EmbeddingRequest) (ai.EmbeddingResponse, error) {
	b := M{"model": r.Model, "input": r.Input, "encoding_format": "float"}
	if r.Dimensions > 0 {
		b["dimensions"] = r.Dimensions
	}
	var x struct {
		Model string
		Usage usage
		Data  []struct {
			Index     int
			Embedding []float32
		}
	}
	_, e := a.httpClient.JSON(ctx, r.Model, "/embeddings", b, &x)
	out := ai.EmbeddingResponse{Model: x.Model, Usage: x.Usage.value(), Vectors: make([][]float32, len(x.Data))}
	if e != nil {
		return out, e
	}
	for _, v := range x.Data {
		if v.Index < 0 || v.Index >= len(x.Data) || out.Vectors[v.Index] != nil || len(v.Embedding) == 0 {
			return out, ai.ErrProvider
		}
		out.Vectors[v.Index] = v.Embedding
	}
	return out, nil
}

func (a *Adapter) Capabilities(model string) ai.Capabilities { return a.httpClient.Capabilities(model) }
func (a *Adapter) Raw(ctx context.Context, model string, b json.RawMessage) (json.RawMessage, error) {
	return a.httpClient.Raw(ctx, model, "/chat/completions", true, b)
}
