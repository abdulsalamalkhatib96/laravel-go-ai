# Security

Report privately through GitHub private vulnerability reporting when enabled or contact the maintainer privately. Include a minimal sanitized reproducer, revision and impact. Never attach credentials, production traces, personal data or sensitive prompts.

Treat model output, tool results, retrieved documents and user prompts as untrusted. Supply authenticated tenant context independently. Enforce object-level authorization and durable idempotency in the host application. No shell, filesystem, SQL, URL or secret tools are bundled. For custom network tools enforce destination and resolved IP allowlists at connection time, restrict redirects, cap response size and apply deadlines. Keep server credentials outside model context.

Review provider retention, consent, regional processing and deletion policies for each deployment. Minimize PII and separate tenant stores. Redact custom logs. The live smoke tests are opt-in and must never run on untrusted pull requests with secrets. Static scans and local tests do not constitute an independent security audit.
