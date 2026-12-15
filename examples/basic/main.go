// Run offline with go run ./examples/basic.
package main

import (
	"context"
	"fmt"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/aitest"
)

func main() {
	p := &aitest.Scripted{Caps: ai.Capabilities{Text: true, Structured: true}, Steps: []aitest.Step{{Response: ai.Response{Parts: []ai.Part{{Text: `{"answer":"hello"}`}}, FinishReason: "stop"}}}}
	c, e := ai.New(ai.Config{}, ai.ProviderRegistration{Name: "demo", Provider: p})
	if e != nil {
		panic(e)
	}
	r := ai.Prompt("Say hello")
	r.Schema = ai.Schema(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`)
	out, e := c.Generate(context.Background(), ai.ModelRef{Provider: "demo", Model: "fixture"}, r)
	if e != nil {
		panic(e)
	}
	v, e := ai.DecodeStructured[struct{ Answer string }](out, r.Schema)
	if e != nil {
		panic(e)
	}
	fmt.Println(v.Answer)
}
