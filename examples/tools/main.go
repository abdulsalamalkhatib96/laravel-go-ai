package main

import (
	"context"
	"fmt"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/tools"
	"time"
)

type policy struct{}

func (policy) Authorize(_ context.Context, p tools.Proposal) bool {
	return p.Principal.Tenant == "demo" && p.Risk == tools.Read
}
func (policy) Approve(context.Context, tools.Proposal) (string, bool) { return "", false }

type value struct {
	N int `json:"n"`
}

func main() {
	s := ai.Schema(`{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}`)
	reg, e := tools.New(policy{}, nil, tools.Tool{Definition: ai.Definition{Name: "double", Input: s}, Output: s, Risk: tools.Read, Timeout: time.Second, Run: tools.Typed(func(_ context.Context, _ tools.Principal, _ string, x value) (value, error) {
		return value{2 * x.N}, nil
	})})
	if e != nil {
		panic(e)
	}
	v, e := reg.Execute(context.Background(), tools.Principal{Tenant: "demo", Subject: "operator"}, ai.Call{ID: "a", Name: "double", Arguments: []byte(`{"n":3}`)})
	if e != nil {
		panic(e)
	}
	fmt.Println(string(v.Data))
}
