# Contributing

Use Go 1.27.5. Keep changes small, update adapter fixtures with contract changes and preserve the dependency-free core.

```sh
test -z "$(gofmt -l .)"
go mod tidy -diff
go vet ./...
go test ./...
go test -race ./...
go test -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
go test -fuzz=FuzzToolJSON -fuzztime=10s .
go test -fuzz=FuzzSSE -fuzztime=10s ./internal/wire
go test -bench=BenchmarkLocalGenerate -benchmem .
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```

The benchmark includes loopback HTTPS with a local fixture. It excludes vendor network and model latency.

For a paid live text smoke test, inject the selected provider's API_KEY and MODEL variables, prefixed by OPENAI_, ANTHROPIC_ or GEMINI_. Run e.g. `AI_LIVE=1 go test -count=1 -run '^TestLive$/^OPENAI$' .`. Omit the subtest filter only when all three accounts are configured. Record the model version, date, latency and outcome without prompts or secrets.

Before any tag, require passing CI, release notes, owner approval and clean consumer resolution. Stable publication also requires provider evidence, security and privacy review, interoperability and upgrade validation.

The opt-in text smoke test sends one generation request per selected
provider with retries disabled, a 30-second timeout and a 48-token output
limit. Run it only with approved test credentials, an explicitly approved
model and budget. Default CI runs local fixtures and needs no API keys.
For release review, record provider retention and regional settings,
tenant boundaries, allowed tools, and how uncertain billing or side effects
are reconciled. Keep any credentials and private prompts out of the record.
