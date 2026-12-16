# laravel-go-ai

A Go inference client and an experimental Laravel Go service. Choose a provider and model explicitly, consume text or SSE, validate structured JSON and run typed tools under your own authorization policy.

**v0.1.0-alpha.1 — Evaluation only.** No live model certification. [Release notes](docs/current-release.md) · [Compatibility matrix](COMPATIBILITY.md) · [Configuration](docs/configuration.md) · [Architecture](docs/architecture.md) · [Security](SECURITY.md) · [Troubleshooting](docs/troubleshooting.md)

## Try it without credentials

Install Go 1.27.5 and run the following commands.

```sh
git clone --branch v0.1.0-alpha.1 https://github.com/abdulsalamalkhatib96/laravel-go-ai.git
cd laravel-go-ai
go mod download
go run ./examples/basic
go run ./examples/tools
go run ./examples/laravel
go test ./...
```

The examples decode a typed answer, execute a read-only tool and send a simulated request through the real Laravel router. They use local fixtures. A new consumer can use `go get github.com/abdulsalamalkhatib96/laravel-go-ai@v0.1.0-alpha.1` and commit the resulting go.mod and go.sum. Verify the chosen revision before deployment.

## Generate text

```go
package main

import (
    "context"
    "fmt"
    "os"
    ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
    "github.com/abdulsalamalkhatib96/laravel-go-ai/providers/openai"
)

func main() {
    model := os.Getenv("OPENAI_MODEL")
    provider, err := openai.New(openai.Config{
        Key: os.Getenv("OPENAI_API_KEY"),
        Models: map[string]ai.Capabilities{model: {Text: true}},
    })
    if err != nil { panic(err) }
    client, err := ai.New(ai.Config{}, ai.ProviderRegistration{Name: "primary", Provider: provider})
    if err != nil { panic(err) }
    out, err := client.Generate(context.Background(),
        ai.ModelRef{Provider: "primary", Model: model}, ai.Prompt("Reply with OK."))
    if err != nil { panic(err) }
    fmt.Println(out.Text())
}
```

Import only your chosen adapter. Use Client as the policy boundary. Provider implementations are low-level building blocks. The optional RawProvider interface accepts trusted, non-streaming generation bodies on a fixed route and bypasses client quotas, validation and normalized refusal handling. Set a deadline and inspect provider errors before consuming raw output.

## Laravel Go

Install `laravel.Package{Client: client}` from this module in the framework Options.Packages slice. Call `laravel.From(r.Context())` from a scoped handler. See [the complete application](examples/laravel/main.go) and [its integration test](examples/laravel/main_test.go).

With DEMO_TOKEN (at least 24 random characters), OPENAI_MODEL and OPENAI_API_KEY injected, the example serves POST /api/ask on loopback port 8080. Use a model supporting streaming and strict JSON output. Send a bearer token and a JSON body such as `{"prompt":"Say hello"}`. Set Accept to text/event-stream for streamed text. The demo accepts five attempts per minute for a single identity. Replace that gate with your authentication, tenant access and quota services for deployment.

## Verification

[Contributing](CONTRIBUTING.md) lists offline tests, fuzzers, local TLS benchmarks and opt-in paid smoke tests. [Change history](CHANGELOG.md) tracks the experimental API. See [MIT license](LICENSE).

## Configuration logging

Formatting a connection or provider configuration with `fmt` or encoding it as JSON now produces a redacted value. Use explicit application configuration fields for persistence. Never log individual credentials or URLs.
