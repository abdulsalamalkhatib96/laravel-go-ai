// Package tools executes validated proposals under application authority.
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"regexp"
	"slices"
	"sort"
	"time"
)

var (
	ErrDenied    = errors.New("tool denied")
	ErrApproval  = errors.New("approval required")
	ErrReplay    = errors.New("operation already claimed")
	ErrExecution = errors.New("tool execution failed")
)

type Risk uint8

const (
	Read Risk = iota + 1
	Write
	Payment
	Destructive
	Communication
)

type Principal struct{ Tenant, Subject string }
type Proposal struct {
	// Arguments is immutable untrusted JSON for object-level authorization.
	Arguments    string
	Principal    Principal
	Name, CallID string
	Risk         Risk
	Digest       [32]byte
}
type Policy interface {
	Authorize(context.Context, Proposal) bool
	// Approve returns an application-issued persistent operation key.
	Approve(context.Context, Proposal) (string, bool)
}

// Journal must atomically and durably reject re-use of a tenant/key pair.
// An uncompleted claim remains blocked until application reconciliation.
type Journal interface {
	Claim(context.Context, Proposal, string) error
	Complete(context.Context, Proposal, string) error
}
type Handler func(context.Context, Principal, string, json.RawMessage) (json.RawMessage, error)
type Tool struct {
	Definition ai.Definition
	Output     ai.Schema
	Risk       Risk
	Timeout    time.Duration
	Run        Handler
}

func Typed[I, O any](fn func(context.Context, Principal, string, I) (O, error)) Handler {
	return func(ctx context.Context, p Principal, key string, b json.RawMessage) (json.RawMessage, error) {
		var in I
		if json.Unmarshal(b, &in) != nil {
			return nil, ai.ErrInvalid
		}
		v, e := fn(ctx, p, key, in)
		if e != nil {
			return nil, e
		}
		return json.Marshal(v)
	}
}

type Registry struct {
	policy  Policy
	journal Journal
	entries map[string]Tool
}

func New(policy Policy, j Journal, ts ...Tool) (*Registry, error) {
	if policy == nil {
		return nil, ai.ErrInvalid
	}
	r := &Registry{policy, j, map[string]Tool{}}
	valid := regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
	for _, t := range ts {
		n := t.Definition.Name
		if !valid.MatchString(n) || r.entries[n].Run != nil || t.Run == nil || t.Risk < Read || t.Risk > Communication || t.Risk != Read && j == nil || t.Timeout <= 0 {
			return nil, ai.ErrInvalid
		}
		if t.Definition.Input.Check() != nil || t.Output.Check() != nil {
			return nil, ai.ErrUnsupportedSchema
		}
		t.Definition.Input = slices.Clone(t.Definition.Input)
		t.Output = slices.Clone(t.Output)
		r.entries[n] = t
	}
	return r, nil
}
func (r *Registry) Definitions() []ai.Definition {
	var a []ai.Definition
	for _, t := range r.entries {
		d := t.Definition
		d.Input = slices.Clone(d.Input)
		a = append(a, d)
	}
	sort.Slice(a, func(i, j int) bool { return a[i].Name < a[j].Name })
	return a
}
func (r *Registry) Execute(parent context.Context, p Principal, a ai.Call) (ai.Result, error) {
	var zero ai.Result
	t, ok := r.entries[a.Name]
	if !ok || p.Subject == "" || p.Tenant == "" || a.ID == "" {
		return zero, ErrDenied
	}
	data := slices.Clone(a.Arguments)
	if e := t.Definition.Input.Validate(data); e != nil {
		return zero, e
	}
	ctx, cancel := context.WithTimeout(parent, t.Timeout)
	defer cancel()
	if e := ctx.Err(); e != nil {
		return zero, e
	}
	q := Proposal{Arguments: string(data), Principal: p, Name: a.Name, CallID: a.ID, Risk: t.Risk, Digest: sha256.Sum256(data)}
	if !r.policy.Authorize(ctx, q) {
		return zero, ErrDenied
	}
	var key string
	if t.Risk != Read {
		if e := ctx.Err(); e != nil {
			return zero, e
		}
		key, ok = r.policy.Approve(ctx, q)
		if !ok || key == "" {
			return zero, ErrApproval
		}
		if !r.policy.Authorize(ctx, q) {
			return zero, ErrDenied
		}
		if e := ctx.Err(); e != nil {
			return zero, e
		}
		if e := r.journal.Claim(ctx, q, key); e != nil {
			return zero, e
		}
	}
	if e := ctx.Err(); e != nil {
		return zero, e
	}
	b, e := t.Run(ctx, p, key, data)
	if ctx.Err() != nil {
		e = ctx.Err()
	} else if e != nil {
		e = ErrExecution
	} else {
		e = t.Output.Validate(b)
	}
	if t.Risk != Read {
		if e != nil {
			return zero, errors.Join(ai.ErrAmbiguous, e)
		}
		if r.journal.Complete(ctx, q, key) != nil {
			return zero, ai.ErrAmbiguous
		}
	}
	if e != nil {
		return zero, e
	}
	return ai.Result{ID: a.ID, Name: a.Name, Data: b}, nil
}
