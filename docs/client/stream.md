# Streams

These methods create JetStream streams. They create, read, pull from and delete
the durable consumers of a stream, and read the state and the messages of a
stream. Each method takes the name of the stream.

## Methods

| Method                                                 | Description                                                      |
| ------------------------------------------------------ | ---------------------------------------------------------------- |
| `StreamCreateOrUpdate(ctx, config)`                    | Create a stream, or change it to agree with the configuration    |
| `ConsumerCreateOrUpdate(ctx, stream, cfg)`             | Create a durable consumer on a stream, or change it              |
| `ConsumerInfo(ctx, stream, name)`                      | Return the configuration and the current state of a consumer     |
| `ConsumerDelete(ctx, stream, name)`                    | Delete a consumer from a stream                                  |
| `ConsumerNames(ctx, stream)`                           | Return the name of each consumer of a stream                     |
| `ConsumerFetch(ctx, stream, name, count, wait, group)` | Pull up to `count` messages of a durable consumer, within `wait` |
| `StreamInfo(ctx, name)`                                | Return the configuration and the current state of a stream       |
| `StreamLastMsg(ctx, name, subject)`                    | Return the last message on a subject                             |
| `StreamRead(ctx, name, from, count)`                   | Read up to `count` messages in order, from the sequence `from`   |
| `StreamPurgeSubject(ctx, name, subject)`               | Remove each message of a subject from a stream                   |

## Usage

```go
err := c.StreamCreateOrUpdate(ctx, jetstream.StreamConfig{
    Name:     "JOBS",
    Subjects: []string{"jobs.>"},
    MaxAge:   24 * time.Hour,
    Storage:  jetstream.FileStorage,
})

err = c.ConsumerCreateOrUpdate(ctx, "JOBS", jetstream.ConsumerConfig{
    Durable:   "jobs-agent",
    AckPolicy: jetstream.AckExplicitPolicy,
})

// Read up to 100 messages from sequence 1.
msgs, err := c.StreamRead(ctx, "AUDIT", 1, 100)

// Pull up to 10 messages of the consumer for the priority group "sink".
msgs, err = c.ConsumerFetch(ctx, "AUDIT", "sink-siem", 10, time.Second, "sink")
```

## Behavior to know

- `StreamRead` returns the messages that the stream has now, and does not wait
  for more. Thus a read of more messages than the stream has returns at once,
  with the messages that it has. A sequence of 0 reads from the first message. A
  `count` less than 1, or more than `MaxStreamReadCount` (10000), is an error.
  Read a longer stream in pages.
- `StreamRead` deletes the consumer that it read with, so a read leaves no
  consumer on the server.
- When the read stops with an error, `StreamRead` returns the messages that it
  read and the error.
- `StreamInfo` and `ConsumerInfo` ask the server each time. Thus the state is
  current.
- `ConsumerFetch` returns the messages that came within `wait`, and no error
  when fewer came, or none. The server ends the pull after `wait`, and the
  client waits for that end. Thus each message that the server sends arrives,
  also on a slow link. A `count` less than 1, or a `wait` of 0 or less, is an
  error. Give the priority group of a consumer with priority groups, and `""`
  for a consumer with none.
- When `ctx` ends first, `ConsumerFetch` returns the messages that came and the
  error of `ctx`. The messages that the server sends after that stay pending
  until the ack wait of the consumer ends. Thus a caller that acks with the ack
  policy `all` stops when `ctx` ends.
- The client keeps the handle of each consumer that `ConsumerFetch` pulls from.
  The handle keeps the pin that NATS gives to the client of a `pinned_client`
  group. Thus each fetch of the client keeps the pin, and a fetch of a different
  client gets no message until the pin moves. The client asks for the handle
  again when the consumer, its stream or the connection is gone.
- `ConsumerInfo`, `ConsumerDelete` and `ConsumerFetch` return an error that
  wraps `jetstream.ErrConsumerNotFound` when the consumer is not there. Use
  `errors.Is` to find it. `ConsumerDelete` forgets the handle of the consumer.
  When a different client deletes the consumer, the next fetch gets no
  responder, and its error wraps `nats.ErrNoResponders`.
- NATS cannot change the deliver policy of a consumer that exists. To change it,
  delete the consumer with `ConsumerDelete`, then make it again with
  `ConsumerCreateOrUpdate`. The new consumer starts at its own deliver policy.
- NATS cannot change the storage type of a stream that exists. For a stream with
  a different storage type, `StreamCreateOrUpdate` keeps the storage type,
  applies the rest of the config, and logs a warning.

`StreamPurgeSubject` writes nothing. It works on a stream that is at its
`max_bytes`. A KV delete on a full bucket fails, because the delete writes a
marker. To remove a key of a full bucket, purge `$KV.<bucket>.<key>` from the
stream `KV_<bucket>`.
