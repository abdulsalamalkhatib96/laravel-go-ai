# Configuration

| Setting | Default | Semantics |
| --- | --- | --- |
| Timeout | 60s | Covers waiting, retries and streaming |
| MaxConcurrent | 16 | Shared in-process slots per client |
| MaxInputBytes / MaxOutputBytes | 1 MiB each | Normalized request and response limits |
| MaxOutputTokens | 1024 | Per generation cap, lowered by Request.MaxTokens |
| MaxInputTokens | disabled | Requires a model-aware EstimateInput for generation |
| Retries | 0 | Up to five additional attempts on explicit 429 or 503 |
| Transport | Go default | Inject only a trusted RoundTripper |

Each adapter needs a Key and a Models map. Set only features confirmed for each actual model. Endpoint includes the API version prefix. Default endpoints are OpenAI /v1, Anthropic /v1 and Gemini /v1beta. Restrict overrides to trusted HTTPS origins. Never derive the endpoint, provider selection, keys, raw body or tool policy from end-user input. Transport hard caps are 8 MiB per response and 1 MiB per SSE frame. Set input limits at the HTTP boundary before decoding.

Use Config.Reserve to atomically reserve per attempt using tenant identity from context, the model, normalized input bytes and output token cap. Its callback receives usage or unknown. Treat nil fields as unknown. For shared quotas use an application-controlled atomic store. Local limits cannot guarantee vendor billing limits. Bound embedding cost with input limits and Reserve. Use separate indexes per provider, model version and dimension. Re-embed before switching models.

Config.Observe receives timing, usage, errors and optional Estimated cost. Supply Config.Price with dated per-million input/output rates and currency. The estimate uses only those two rates. Cached, reasoning, special tool fees and provider-specific accounting may require custom reconciliation. Track tool execution through a handler decorator. Callbacks must be concurrency safe. Do not log bodies or arguments.

Retries use jitter and exponential backoff with Retry-After as a floor. No billing idempotency is implied. GenerateWithFallback requires an explicit authorization callback and one alternate model. It accepts only text or structured generation without tools after an explicit overload rejection. Recheck privacy, data residency and cost for the alternate. Source reports the selected model.

Rejected generation and embedding results do not return usable parts or vectors. An overload response carrying partial output or usage is treated as ambiguous. The original provider error remains available with errors.Is. Neither automatic retry nor fallback is permitted in this case. Settle any reported usage even for failed attempts. Non-finite cost estimates are unknown. The opt-in live smoke test requires an exact OK reply after trimming whitespace and records elapsed time without logging the returned text.

For HTTP errors, the adapters inspect at most 64 KiB and keep only known
token counters. Only an empty response or a recognized error-only envelope
can trigger overload retry or approved fallback. Mixed, oversized, malformed
and unrecognized responses produce ErrAmbiguous. A response truncated
before any complete usage record can be decoded has unknown cost.
Streaming settlement uses the latest cumulative counters received, even
when a later size check, refusal or disconnect prevents a usage event from
reaching the caller. An OpenAI terminal length or filtering error permits
reading one additional bounded usage frame under the original deadline.
Consume each stream from one goroutine and close it on early return.

Reported agent totals can exceed the configured budget if a provider reports
an overrun. Errors can match both ErrBudget and a provider failure. Do not
retry a side effect based on either error. Cancellation before approval
or journal entry preserves the operation key. Once a claim is attempted,
reconcile the journal before scheduling another attempt.
