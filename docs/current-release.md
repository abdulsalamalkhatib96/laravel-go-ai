# AI v0.1.0-alpha.1

**Alpha for evaluation.** The Laravel Go integration targets `go.laravel.com v0.3.0`. Verification uses Go 1.27.5.

First public evaluation build with text generation, streaming, embeddings, structured responses, policy-controlled tools and a Laravel Go adapter. Ambiguous responses suppress replay. The client accounts for known usage after failures and checks streamed tool calls.

## Installation

```sh
go get github.com/abdulsalamalkhatib96/laravel-go-ai@v0.1.0-alpha.1
```

## Before upgrading

Tests use local HTTPS fixtures. No live provider or model is certified. Validate provider access, data handling, cost limits and side-effect policies before deployment. Security, privacy and live interoperability reviews remain open.
