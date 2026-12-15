// Package anthropic implements the Messages API.
package anthropic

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
	w, e := wire.New(c, "https://api.anthropic.com/v1", "X-Api-Key", "", http.Header{"Anthropic-Version": {"2023-06-01"}}, ai.Capabilities{Streaming: true, Tools: true, Structured: true})
	if e != nil {
		return nil, e
	}
	return &Adapter{w}, nil
}
func body(r ai.Request) M {
	b := M{"model": r.Model, "max_tokens": r.MaxTokens}
	var msgs, tools []M
	for _, m := range r.Messages {
		role := m.Role
		var parts []M
		for _, p := range m.Parts {
			if a := p.Call; a != nil {
				parts = append(parts, M{"type": "tool_use", "id": a.ID, "name": a.Name, "input": a.Arguments})
			} else if t := p.Result; t != nil {
				role = ai.User
				parts = append(parts, M{"type": "tool_result", "tool_use_id": t.ID, "content": string(t.Data)})
			} else {
				parts = append(parts, M{"type": "text", "text": p.Text})
			}
		}
		if role == ai.System {
			b["system"] = parts
		} else {
			msgs = append(msgs, M{"role": role, "content": parts})
		}
	}
	b["messages"] = msgs
	for _, t := range r.Tools {
		tools = append(tools, M{"name": t.Name, "description": t.Description, "input_schema": t.Input})
	}
	if len(tools) > 0 {
		b["tools"] = tools
	}
	if r.Schema != nil {
		b["output_config"] = M{"format": M{"type": "json_schema", "schema": r.Schema}}
	}
	return b
}

type block struct {
	Type, Text, ID, Name string
	Input                json.RawMessage
	Partial              string `json:"partial_json"`
}
type usage struct {
	Input  *int64 `json:"input_tokens"`
	Output *int64 `json:"output_tokens"`
	Cached *int64 `json:"cache_read_input_tokens"`
}
type reply struct {
	Model   string
	Content []block
	Finish  string `json:"stop_reason"`
	Usage   usage
}

func (a *Adapter) Generate(ctx context.Context, r ai.Request) (ai.Response, error) {
	var x reply
	id, e := a.httpClient.JSON(ctx, r.Model, "/messages", body(r), &x)
	out := ai.Response{RequestID: id, Model: x.Model, FinishReason: x.Finish, Usage: ai.Usage{Input: x.Usage.Input, Output: x.Usage.Output, Cached: x.Usage.Cached}}
	if e != nil {
		return out, e
	}
	for _, v := range x.Content {
		switch v.Type {
		case "text":
			out.Parts = append(out.Parts, ai.Part{Text: v.Text})
		case "tool_use":
			out.Parts = append(out.Parts, ai.Part{Call: &ai.Call{ID: v.ID, Name: v.Name, Arguments: v.Input}})
		default:
			return out, ai.ErrUnsupported
		}
	}
	return out, stop(x.Finish)
}
func stop(s string) error {
	if e := ai.FinishError(s); e != nil {
		return e
	}
	switch s {
	case "end_turn", "stop_sequence", "tool_use":
		return nil
	}
	return ai.ErrProvider
}
func (a *Adapter) Stream(ctx context.Context, r ai.Request) (ai.Stream, error) {
	b := body(r)
	b["stream"] = true
	res, e := a.httpClient.Post(ctx, r.Model, "/messages", b)
	if e != nil {
		return nil, e
	}
	var model, finish string
	var u ai.Usage
	var call *ai.Call
	var buf strings.Builder
	active := false
	index := 0
	return wire.SSE(ctx, res, func(data string) ([]ai.Event, error) {
		var x struct {
			Type    string
			Message reply
			Index   int
			Block   block `json:"content_block"`
			Delta   struct {
				block
				Finish string `json:"stop_reason"`
			}
			Usage usage
		}
		if json.Unmarshal([]byte(data), &x) != nil {
			return nil, ai.ErrProvider
		}
		o := ai.Response{Model: model}
		switch x.Type {
		case "ping":
			return nil, nil
		case "message_start":
			model = x.Message.Model
			u.Input = x.Message.Usage.Input
			u.Cached = x.Message.Usage.Cached
		case "content_block_start":
			if active || x.Index != index {
				return nil, ai.ErrProvider
			}
			active = true
			switch x.Block.Type {
			case "tool_use":
				call = &ai.Call{ID: x.Block.ID, Name: x.Block.Name, Arguments: x.Block.Input}
				buf.Reset()
			case "text":
				if x.Block.Text != "" {
					o.Parts = []ai.Part{{Text: x.Block.Text}}
				}
			default:
				return nil, ai.ErrUnsupported
			}
		case "content_block_delta":
			if !active || x.Index != index {
				return nil, ai.ErrProvider
			}
			if x.Delta.Type == "text_delta" && call == nil {
				o.Parts = []ai.Part{{Text: x.Delta.Text}}
			} else if x.Delta.Type == "input_json_delta" && call != nil {
				buf.WriteString(x.Delta.Partial)
				if buf.Len() > 1<<20 {
					return nil, ai.ErrTruncated
				}
			} else {
				return nil, ai.ErrProvider
			}
		case "content_block_stop":
			if !active || x.Index != index {
				return nil, ai.ErrProvider
			}
			active = false
			index++
			if call != nil {
				if buf.Len() > 0 {
					call.Arguments = json.RawMessage(buf.String())
				}
				valid := false
				for _, d := range r.Tools {
					if d.Name == call.Name && d.Input.Validate(call.Arguments) == nil {
						valid = true
					}
				}
				if !valid || call.ID == "" {
					return nil, ai.ErrStructured
				}
				o.Parts = []ai.Part{{Call: call}}
				call = nil
			}
		case "message_delta":
			finish = x.Delta.Finish
			u.Output = x.Usage.Output
			o.Usage = u
			return wire.Events(o, true), nil
		case "message_stop":
			if active {
				return nil, ai.ErrAmbiguous
			}
			if e := stop(finish); e != nil {
				return nil, e
			}
			o.FinishReason = finish
		default:
			return nil, ai.ErrProvider
		}
		return wire.Events(o, false), nil
	}), nil
}

func (a *Adapter) Capabilities(model string) ai.Capabilities { return a.httpClient.Capabilities(model) }
func (a *Adapter) Raw(ctx context.Context, model string, b json.RawMessage) (json.RawMessage, error) {
	return a.httpClient.Raw(ctx, model, "/messages", true, b)
}
