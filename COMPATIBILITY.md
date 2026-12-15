# Compatibility

Development snapshot, no supported release tags yet. Minimum language version Go 1.27. Local Linux amd64 verification uses Go 1.27.5. The experimental adapter targets only go.laravel.com v0.3.0 (laravel/go-framework dd3169b0f6b76af4b5de96b4a7ca2f7c3ba928a8). Verified go.mod, package_test.go and ServicesOf at that tag and ran a clean laravel.New application before integration. The core imports only the standard library. There is no workflow, persistence or MCP adapter.

| REST adapter | Generate | SSE | Closed JSON schema | Function tools | Embeddings |
| --- | --- | --- | --- | --- | --- |
| OpenAI v1 Chat Completions | yes | yes | yes | yes | float |
| Anthropic v1 Messages 2023-06-01 | yes | yes | yes | yes | no |
| Gemini Developer v1beta | yes | yes | yes | no | batch |

These are adapter features, subject to operator model allowlists. No specific live model is certified. Gemini function calls with thought signatures are outside this contract. No images, streaming structured output, mixed schema and tool mode or automatic provider fallback. REST is deliberate to control redirects, byte limits, retries and event delivery in a single transport. No official provider SDK dependency. Re-run contract and live tests before a model, API or framework upgrade. Pin a reviewed commit until a release is approved.
