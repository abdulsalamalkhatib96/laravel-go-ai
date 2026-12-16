// Package agents runs sequential, finite inference/tool loops.
package agents

import (
	"context"
	"encoding/json"
	"errors"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/tools"
	"math"
	"slices"
	"time"
)

type Reason string

const (
	Complete Reason = "complete"
	Refused  Reason = "refused"
	Budget   Reason = "budget"
	Approval Reason = "approval_required"
	Canceled Reason = "canceled"
	Partial  Reason = "partial_failure"
	Loop     Reason = "loop"
)

type Outcome struct {
	Reason               Reason
	Response             ai.Response
	Calls, Tools, Tokens int
}
type Agent struct {
	Client                                                *ai.Client
	Model                                                 ai.ModelRef
	Registry                                              *tools.Registry
	Timeout                                               time.Duration
	MaxCalls, MaxTools, MaxTokens, OutputTokens, MaxBytes int
	// EstimateInput must conservatively bound the model-specific prompt tokens.
	EstimateInput func(ai.Request) int
}

func (a Agent) Run(parent context.Context, p tools.Principal, prompt string) (o Outcome, err error) {
	o.Reason = Partial
	if a.Client == nil || a.Registry == nil || a.Timeout <= 0 || a.MaxCalls <= 0 || a.MaxTools < 0 || a.MaxTokens <= 0 || a.OutputTokens <= 0 || a.MaxBytes <= 0 || a.EstimateInput == nil || prompt == "" || p.Subject == "" || p.Tenant == "" {
		return o, ai.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(parent, a.Timeout)
	defer cancel()
	defer func() {
		switch {
		case errors.Is(err, ai.ErrAmbiguous):
			o.Reason = Partial
		case errors.Is(err, tools.ErrApproval):
			o.Reason = Approval
		case errors.Is(err, tools.ErrDenied), errors.Is(err, ai.ErrRefused):
			o.Reason = Refused
		case errors.Is(err, ai.ErrBudget):
			o.Reason = Budget
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			o.Reason = Canceled
		}
	}()
	client := a.Client.WithoutRetries()
	r := ai.Prompt(prompt)
	r.Tools = a.Registry.Definitions()
	r.MaxTokens = a.OutputTokens
	r.Model = a.Model.Model
	seen := map[string]bool{}
	ids := map[string]bool{}
	for o.Calls < a.MaxCalls {
		if ctx.Err() != nil {
			return o, ctx.Err()
		}
		b, e := json.Marshal(r)
		if e != nil || len(b) > a.MaxBytes {
			return o, ai.ErrBudget
		}
		input := a.EstimateInput(r)
		remaining := a.MaxTokens - o.Tokens
		if input <= 0 || input > remaining-a.OutputTokens {
			return o, ai.ErrBudget
		}
		o.Calls++
		o.Tokens += input + a.OutputTokens
		v, e := client.Generate(ctx, a.Model, r)
		o.Response = v
		u := v.Usage
		if u.Input != nil && u.Output != nil {
			capacity := int64(math.MaxInt - (a.MaxTokens - remaining))
			if *u.Input < 0 || *u.Output < 0 || *u.Input > capacity || *u.Output > capacity-*u.Input {
				return o, errors.Join(ai.ErrBudget, e)
			}
			used := int(*u.Input + *u.Output)
			// Mixed accounting conventions can exclude cached or reasoning tokens.
			if u.Cached != nil || u.Reasoning != nil {
				used = max(used, input+a.OutputTokens)
			}
			o.Tokens += used - input - a.OutputTokens
			if used > remaining {
				return o, errors.Join(ai.ErrBudget, e)
			}
		}
		if e != nil {
			return o, e
		}
		if payload, _ := json.Marshal(v.Parts); len(payload) > a.MaxBytes-len(b) {
			return o, ai.ErrBudget
		}
		var calls []ai.Call
		for _, part := range v.Parts {
			if t := part.Call; t != nil {
				args, e := ai.ParseJSON(t.Arguments)
				if e != nil {
					return o, e
				}
				canonical, _ := json.Marshal(args)
				k := t.Name + ":" + string(canonical)
				if seen[k] || ids[t.ID] {
					o.Reason = Loop
					return o, errors.New("repeated tool call")
				}
				seen[k] = true
				ids[t.ID] = true
				calls = append(calls, *t)
			}
		}
		if len(calls) == 0 {
			o.Reason = Complete
			return o, nil
		}
		if len(calls) > a.MaxTools-o.Tools || o.Calls >= a.MaxCalls {
			return o, ai.ErrBudget
		}
		r.Messages = append(slices.Clone(r.Messages), ai.Message{Role: ai.Assistant, Parts: v.Parts})
		for _, t := range calls {
			o.Tools++
			result, e := a.Registry.Execute(ctx, p, t)
			if e != nil {
				return o, e
			}
			r.Messages = append(r.Messages, ai.Message{Role: ai.Tool, Parts: []ai.Part{{Result: &result}}})
			if b, _ := json.Marshal(r); len(b) > a.MaxBytes {
				return o, ai.ErrBudget
			}
		}
	}
	return o, ai.ErrBudget
}
