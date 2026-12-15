// Package ai provides bounded, provider-independent inference.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
)

var (
	ErrUnsupported       = errors.New("unsupported model or capability")
	ErrUnsupportedSchema = errors.New("unsupported schema")
	ErrInvalid           = errors.New("invalid request")
	ErrRefused           = errors.New("provider refusal")
	ErrTimeout           = context.DeadlineExceeded
	ErrRateLimit         = errors.New("rate limited")
	ErrTransient         = errors.New("temporary provider failure")
	ErrAuth              = errors.New("authentication or configuration failure")
	ErrProvider          = errors.New("invalid provider response")
	ErrTruncated         = errors.New("output truncated")
	ErrStructured        = errors.New("invalid structured output")
	ErrAmbiguous         = errors.New("unknown request outcome")
	ErrBudget            = errors.New("budget exceeded")
)

type Failure struct {
	Kind       error
	Status     int
	RetryAfter time.Duration
}

func (f *Failure) Error() string { return f.Kind.Error() }
func (f *Failure) Unwrap() error { return f.Kind }

type ModelRef struct{ Provider, Model string }
type Capabilities struct{ Text, Streaming, Structured, Tools, Embeddings bool }
type Provider interface {
	Capabilities(string) Capabilities
	Generate(context.Context, Request) (Response, error)
	Stream(context.Context, Request) (Stream, error)
}
type Embedder interface {
	Embed(context.Context, EmbeddingRequest) (EmbeddingResponse, error)
}
type RawProvider interface {
	Raw(context.Context, string, json.RawMessage) (json.RawMessage, error)
}
type ProviderRegistration struct {
	Name     string
	Provider Provider
}
type Role string

const (
	User      Role = "user"
	Assistant Role = "assistant"
	System    Role = "system"
	Tool      Role = "tool"
)

type Call struct {
	ID, Name  string
	Arguments json.RawMessage
}
type Result struct {
	ID, Name string
	Data     json.RawMessage
}
type Part struct {
	Text   string
	Call   *Call
	Result *Result
}
type Message struct {
	Role  Role
	Parts []Part
}

func Prompt(s string) Request { return Request{Messages: []Message{{User, []Part{{Text: s}}}}} }

type Definition struct {
	Name, Description string
	Input             Schema
}
type Request struct {
	Model     string
	Messages  []Message
	Tools     []Definition
	Schema    Schema
	MaxTokens int
}
type Usage struct{ Input, Output, Cached, Reasoning *int64 }
type Response struct {
	Parts                          []Part
	FinishReason, RequestID, Model string
	Usage                          Usage
	Source                         ModelRef
}

func (r Response) Text() string {
	var s strings.Builder
	for _, p := range r.Parts {
		s.WriteString(p.Text)
	}
	return s.String()
}

type EmbeddingRequest struct {
	Model      string
	Input      []string
	Dimensions int
}
type EmbeddingResponse struct {
	Model      string
	Vectors    [][]float32
	Dimensions int
	Usage      Usage
	Source     ModelRef
}
type Stream interface {
	Recv() (Event, error)
	Close() error
}
type Kind string

const (
	TextDelta     Kind = "text"
	ToolCallDelta Kind = "tool"
	UsageEvent    Kind = "usage"
	Finish        Kind = "finish"
	Error         Kind = "error"
)

type Event struct {
	Kind                                 Kind
	Text, FinishReason, RequestID, Model string
	Call                                 *Call
	Usage                                Usage
	Source                               ModelRef
}
type Price struct {
	Currency, Date                    string
	InputPerMillion, OutputPerMillion float64
}

func (u Usage) Estimate(p Price) (float64, bool) {
	if u.Input == nil || u.Output == nil || *u.Input < 0 || *u.Output < 0 || math.IsNaN(p.InputPerMillion+p.OutputPerMillion) || math.IsInf(p.InputPerMillion+p.OutputPerMillion, 0) || p.Currency == "" || p.Date == "" || p.InputPerMillion < 0 || p.OutputPerMillion < 0 {
		return 0, false
	}
	amount := (float64(*u.Input)*p.InputPerMillion + float64(*u.Output)*p.OutputPerMillion) / 1e6
	if math.IsInf(amount, 0) || math.IsNaN(amount) {
		return 0, false
	}
	return amount, true
}

// Cost is an estimate based on a specific operator price table.
type Cost struct {
	Amount         float64
	Currency, Date string
	Known          bool
}
