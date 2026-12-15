# Change history

## Unreleased

- Discard invalid generation and embedding results, settle reported usage after partial failures and prevent retry or fallback on ambiguous requests. Reject non-finite cost estimates.

- Added model registration, usage and budget hooks, bounded streaming, strict JSON validation and embeddings.
- Added OpenAI, Anthropic and Gemini REST adapters with explicit capability declarations.
- Added policy-controlled tools, sequential agents, scripted fixtures and an experimental Laravel Go v0.3.0 adapter.
- Pinned golang.org/x/net v0.64.0 for GO-2026-7051.

No release gates or compatibility promises are implied by this snapshot.
