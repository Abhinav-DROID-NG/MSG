# ADR 0003: Long-polling instead of SSE or WebSockets

Status: accepted

## Context

Clients must see new messages promptly (`msg chat`, `msg read --follow`)
while the relay also stores messages for offline recipients. The options:

- **WebSockets**: not in the standard library; would add a dependency or a
  hand-written framing implementation.
- **Server-sent events**: possible with `net/http`, but needs a separate
  acknowledgement path, reconnection and replay logic, and keeps a
  connection open per client indefinitely.
- **Long-polling**: a plain `GET /v1/inbox?wait=25` that returns at once if
  messages are pending and otherwise waits up to 30 seconds.

## Decision

Use long-polling. The messaging service keeps an in-memory notifier with one
channel per waiting recipient, created and removed under a mutex. Sending a
message closes the recipient's channel, which wakes every waiting request;
it then re-reads the queue. Delivery is confirmed separately with
`POST /v1/inbox/ack`, after which rows are deleted. The server's
`WriteTimeout` (40 s) is longer than the longest wait (30 s); shutdown wakes
all waiters at once.

## Consequences

- The same endpoint serves both offline delivery and live chat; nothing is
  delivered "only" over a push channel, so nothing is lost on disconnect.
- Works through ordinary HTTP proxies and load balancers.
- Up to one extra round trip of latency after each batch, and one idle
  request per online client. Fine at MSG's scale.
- The notifier is per-process, so the relay runs as a single instance. A
  multi-instance relay would need a shared notification mechanism.
