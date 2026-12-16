package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"

	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
)

// Keep only known counters. Never attach a response body to an error.
type rejection struct {
	cause error
	usage ai.Usage
}

func (r *rejection) Error() string           { return r.cause.Error() }
func (r *rejection) Unwrap() error           { return r.cause }
func (r *rejection) ReportedUsage() ai.Usage { return r.usage }

// Non-success responses can still contain generated results. An unreadable
// rejection cannot establish whether another request would duplicate work.
func rejected(ctx context.Context, body io.Reader, failure *ai.Failure) error {
	const maxBytes = 64 << 10
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if ctx.Err() != nil || err != nil || len(data) > maxBytes {
		return errors.Join(lost(ctx), failure)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return failure
	}
	parsed, err := ai.ParseJSON(data)
	fields, ok := parsed.(map[string]any)
	if err != nil || !ok {
		return errors.Join(ai.ErrAmbiguous, failure)
	}
	if explicitRejection(fields) {
		return failure
	}
	u := readUsage(data)
	if nested, ok := fields["error"].(map[string]any); ok && u == (ai.Usage{}) {
		encoded, _ := json.Marshal(nested)
		u = readUsage(encoded)
	}
	return &rejection{errors.Join(ai.ErrAmbiguous, failure), u}
}

// Allow only documented error metadata. Extra content or malformed
// envelopes make the outcome uncertain, even on a rate-limit status.
func explicitRejection(fields map[string]any) bool {
	for k, v := range fields {
		switch k {
		case "error":
		case "type":
			if v != "error" {
				return false
			}
		case "request_id":
			if _, ok := v.(string); !ok {
				return false
			}
		default:
			return false
		}
	}
	body, ok := fields["error"].(map[string]any)
	if !ok || len(body) == 0 {
		return false
	}
	for k, v := range body {
		switch k {
		case "message", "code", "status", "type", "param":
			switch v.(type) {
			case string, json.Number, nil:
			default:
				return false
			}
		default:
			return false
		}
	}
	return true
}

// The final event may not reach the caller (refusal, incomplete stream,
// size limit). Keep the latest cumulative counters separately from the queue.
type counters struct {
	mu    sync.Mutex
	usage ai.Usage
}

func (c *counters) ReportedUsage() ai.Usage { c.mu.Lock(); defer c.mu.Unlock(); return c.usage }
func (c *counters) capture(u ai.Usage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if u.Input != nil {
		c.usage.Input = u.Input
	}
	if u.Output != nil {
		c.usage.Output = u.Output
	}
	if u.Cached != nil {
		c.usage.Cached = u.Cached
	}
	if u.Reasoning != nil {
		c.usage.Reasoning = u.Reasoning
	}
}

func readUsage(data []byte) ai.Usage {
	type tokens struct {
		Input         *int64 `json:"input_tokens"`
		Output        *int64 `json:"output_tokens"`
		Cached        *int64 `json:"cache_read_input_tokens"`
		Prompt        *int64 `json:"prompt_tokens"`
		Completion    *int64 `json:"completion_tokens"`
		PromptDetails struct {
			Cached *int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionDetails struct {
			Reasoning *int64 `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	}
	var v struct {
		Usage         tokens
		Message       struct{ Usage tokens }
		UsageMetadata *struct{ PromptTokenCount, CandidatesTokenCount, CachedContentTokenCount, ThoughtsTokenCount *int64 }
	}
	if json.Unmarshal(data, &v) != nil {
		return ai.Usage{}
	}
	if g := v.UsageMetadata; g != nil {
		return ai.Usage{Input: g.PromptTokenCount, Output: g.CandidatesTokenCount, Cached: g.CachedContentTokenCount, Reasoning: g.ThoughtsTokenCount}
	}
	u := v.Usage
	if u.Prompt != nil || u.Completion != nil {
		return ai.Usage{Input: u.Prompt, Output: u.Completion, Cached: u.PromptDetails.Cached, Reasoning: u.CompletionDetails.Reasoning}
	}
	if u.Input == nil && u.Output == nil && u.Cached == nil {
		u = v.Message.Usage
	}
	return ai.Usage{Input: u.Input, Output: u.Output, Cached: u.Cached}
}
