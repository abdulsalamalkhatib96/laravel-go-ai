# Troubleshooting

Use errors.Is for sentinel errors and errors.As for *ai.Failure with HTTP status and RetryAfter.

| Symptom | Action |
| --- | --- |
| ErrUnsupported or ErrUnsupportedSchema | Verify the allowlist and closed schema subset. Avoid combining tools or streaming with structured output. |
| ErrInvalid / ErrAuth | Check message order, model spelling, credentials and versioned HTTPS endpoint. Do not log secrets. |
| ErrTruncated or ErrStructured | Discard incomplete output. Review limits or payload shape before a new request. |
| ErrRefused | Respect the refusal and stop tool execution. |
| ErrRateLimit / ErrTransient | Honor RetryAfter and the overall budget. |
| ErrAmbiguous / interrupted stream | Preserve partial text separately. Reconcile side effects and billing before any replay. |
| ErrProvider | Check provider contract fixtures and model behavior using sanitized metadata. |
| ErrBudget / timeout | Inspect quotas, cancellation, stream closure and callback deadlines. |
| Laravel 400 before handler | Use an allowed host such as localhost for the example. Keep TrustHosts enabled. |
| ErrApproval / ErrReplay | Return to the application approval or reconciliation flow. Never issue a replacement key just to retry. |

For upgrades, pin the current revision, compare the compatibility matrix, update one dependency at a time, rerun tests and real smoke checks, then promote the reviewed revision. There is no migration guarantee before v1.
