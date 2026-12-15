# Architecture

The root package depends only on Go's standard library. Client stores an immutable registry and a bounded semaphore. It resolves a ModelRef, checks model capabilities, message ordering, schemas and limits, reserves quota, calls the selected adapter and validates output. Each adapter owns its wire format. The shared HTTPS transport rejects redirects and limits response bodies. Requests do not start during registration.

## Streaming lifecycle

Stream holds one client slot through Finish, failure, cancellation or Close. Read Recv sequentially and defer Close even when breaking early. SSE is pull-based. A final provider marker is required. Unexpected EOF wraps ErrAmbiguous. ToolCallDelta carries an assembled, validated proposal. Discard proposals if the stream subsequently fails. Only non-streaming Generate is used by agents. The server example flushes after each event and returns on write failure. Verify proxy buffering independently.

## Structured output

Use explicit ai.Schema JSON with an object root. Declare properties, required listing every key and additionalProperties false on each object. Supported leaves are string, boolean, finite number and integer within ±(2^53−1). Arrays require items. Unrecognized schema keywords fail upfront. JSON input rejects repeated keys, invalid UTF-8, trailing data, sizes over 1 MiB and depths over 32. Match struct tags exactly and keep fields distinct under case folding. Go decoding can otherwise map distinct names to the same field. Schema compliance cannot establish factual correctness. See examples/basic.

## Tool execution

Pass an authenticated tools.Principal directly from application scope. The immutable registry validates both schemas and isolates the model from handler capabilities. Policy.Authorize must check resource ownership using the supplied arguments. A mutation additionally needs Approve, a second authorization check and a durable Journal. Bind approval to tenant, subject, operation, argument digest and expiry. Use an application-issued business key independent of the model call ID. Atomically claim before executing, forward the key to the downstream service, mark complete on validated success, and leave uncertain claims blocked for reconciliation. Do not store the entire Proposal by default.

agents.Agent runs serially. Configure every limit and a conservative EstimateInput. Identical canonical proposals and repeated IDs stop the loop. The agent disables inference retries, reserves estimated input plus the generation cap before each call and settles known usage conservatively. Unknown tokens retain the reservation. The byte limit covers serialized conversation state. Calls and Tools count attempts. Check Outcome.Reason and the returned error. Partial operations have no automatic rollback. A canceled handler must respect ctx.Done. In-process Go code cannot forcibly terminate a callback that ignores cancellation.

## Ownership

Laravel owns application scope and shutdown. The caller owns custom transports, persistence and policy implementations. Constructors create no worker pool or database connection. No implicit tool registration, conversation cache, durable execution or global app singleton. Missing Laravel service scope panics according to ServicesOf. Use a scoped request or job context.
