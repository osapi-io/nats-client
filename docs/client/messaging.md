# Messaging

These methods publish messages, and give the messages of a subject or a consumer
to a handler. `Publish`, `PublishMsg` and `Consume` use JetStream.
`PublishCore`, `Request`, `Respond`, `Subscribe` and `QueueSubscribe` use core
NATS. Core NATS does not keep a message. A message goes only to the subscribers
that listen at that time.

## Methods

| Method                                          | Description                                                             |
| ----------------------------------------------- | ----------------------------------------------------------------------- |
| `Publish(ctx, subject, data)`                   | Publish a message to a JetStream subject                                |
| `PublishMsg(ctx, msg)`                          | Publish a message with its headers, such as `Nats-Msg-Id`, to JetStream |
| `PublishCore(ctx, subject, data)`               | Publish a message with core NATS                                        |
| `Request(ctx, subject, data)`                   | Send a request with core NATS and return the reply                      |
| `Respond(ctx, msg, data)`                       | Send data as the reply to the request `msg`                             |
| `Subscribe(ctx, subject, handler)`              | Give each core NATS message on a subject to the handler                 |
| `QueueSubscribe(ctx, subject, queue, handler)`  | Give each message on a subject to one member of a queue group           |
| `Refusal(subject)`                              | Return why the server refused the last subscribe to a subject           |
| `Consume(ctx, stream, consumer, handler, opts)` | Give each message of a durable consumer to the handler                  |
| `MessageContext(ctx, header)`                   | Return `ctx` with the trace context of the headers of a message         |
| `NewSlots(n)`                                   | Return `n` places for messages that more `Consume` calls share          |

## Types

| Type                      | Description                                                           |
| ------------------------- | --------------------------------------------------------------------- |
| `MsgHandler`              | `func(ctx context.Context, msg *nats.Msg)`                            |
| `JetStreamMessageHandler` | `func(ctx context.Context, msg jetstream.Msg) error`                  |
| `ConsumeOptions`          | The maximum count of messages that `Consume` handles at the same time |
| `Slots`                   | The places for messages that more `Consume` calls share               |

## Usage

```go
err := c.Publish(ctx, "jobs.query.web-01", []byte(jobID))

err = c.Consume(ctx, "JOBS", "jobs-agent",
    func(ctx context.Context, msg jetstream.Msg) error {
        return process(ctx, msg.Data())
    },
    &client.ConsumeOptions{MaxInFlight: 10},
)

// Two consumers of one kind of work handle at most 10 messages together.
slots := client.NewSlots(10)
go c.Consume(ctx, "JOBS", "jobs-agent_query_any", handle,
    &client.ConsumeOptions{Slots: slots})
err = c.Consume(ctx, "JOBS", "jobs-agent_query_web-01", handle,
    &client.ConsumeOptions{Slots: slots})

sub, err := c.Subscribe(ctx, "enroll.response.web-01",
    func(ctx context.Context, msg *nats.Msg) {
        handle(ctx, msg.Data)
    })
defer sub.Unsubscribe()

_, err = c.QueueSubscribe(ctx, "enroll.request", "controllers",
    func(ctx context.Context, msg *nats.Msg) {
        _ = c.Respond(ctx, msg, answer(ctx, msg.Data))
    })
```

## Behavior to know

- The headers of each published message have the trace context of `ctx`. The
  `ctx` of a handler has the trace context of the message. Thus the work of a
  handler is in the trace of the request that published the message. See
  [Telemetry](telemetry.md).
- `Consume` runs up to `MaxInFlight` handlers at the same time. The default is
  `DefaultMaxInFlight`, 10. It fetches only as many messages as it has free
  handlers for, so a message that it fetched does not wait for its `AckWait`.
- Two `Consume` calls with the same `Slots` share its places, in place of
  `MaxInFlight`. Thus two consumers of one kind of work have one limit. A
  `Consume` with `Slots` takes a place before each fetch, and fetches one
  message at a time. Thus a fetch that waits for a message holds one place, and
  the other `Consume` can take the rest. When all places but one are in use, the
  two take the last place in turns, one fetch at a time.
- `Consume` acknowledges a message when the handler returns nil. When the
  handler returns an error or panics, `Consume` sends a negative
  acknowledgement. Then JetStream sends the message again, after the `BackOff`
  of the consumer if it has one. When the error wraps `ErrTerminate`, `Consume`
  ends the message, and JetStream does not send it again. When the error wraps
  `ErrInProgress`, `Consume` sends only `InProgress`, and no acknowledgement.
  The message stays pending, and its `AckWait` starts again. Use it for a
  message that is still in work, such as a job that runs when JetStream sends it
  again. `Consume` does not log this error, and the span and the metric do not
  show it as a failure.
- When a fetch fails, `Consume` tries again after 100 ms. The wait doubles after
  each failure, up to 5 s. When the connection is closed, or the consumer or its
  stream is gone, `Consume` returns the error, so the caller can make the
  consumer again.
- `Consume` runs until `ctx` ends, and then returns `ctx.Err()`. A wait for a
  message also stops when `ctx` ends. Thus a shutdown does not wait for the pull
  request to expire. `Consume` returns only after each handler that it started
  has returned.
- `Request` waits for the reply until the deadline of `ctx`. When `ctx` has no
  deadline, it waits `DefaultRequestTimeout`, 15 s. A `Close` during the wait
  ends the request with `nats.ErrConnectionClosed`. `Request` with a `ctx` that
  ended sends nothing.
- `Respond` sends the reply to the reply subject of `msg`. A `msg` with no reply
  subject returns `nats.ErrMsgNoReply`. `Respond` with a `ctx` that ended sends
  nothing.
- `QueueSubscribe` is `Subscribe` as a member of the queue group `queue`. NATS
  gives each message on the subject to one member of the group only. Thus each
  controller of a cluster can subscribe to a request subject, and only one
  controller answers each request. The other rules of `Subscribe` apply to
  `QueueSubscribe` too.
- A panic in a `Subscribe` handler does not stop the process. The span of the
  message records it as an error.
- `Subscribe` with a `ctx` that ended subscribes nothing. The end of `ctx`
  unsubscribes. An unsubscribe by hand also stops the watch of `ctx`, through
  the closed handler of the subscription. A caller that sets its own closed
  handler replaces that one, and the watch then lasts until `ctx` ends.
- NATS checks the permission of a subscription after `Subscribe` returned. A
  subscription that the server refuses still looks valid, and gets no message.
  `Refusal(subject)` returns the error of the server, which wraps
  `nats.ErrPermissionViolation`, or nil. The error arrives some time after the
  subscribe, so ask from time to time. The next `Subscribe` or `QueueSubscribe`
  to the subject forgets it.
- A `Publish` on a client that is not connected has its span and its metric, as
  the other calls do.
