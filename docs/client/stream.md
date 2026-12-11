# Streams

These methods create JetStream streams. They create, read and delete the durable
consumers of a stream, and read the state and the messages of a stream. Each
method takes the name of the stream.

## Methods

| Method                                     | Description                                                    |
| ------------------------------------------ | -------------------------------------------------------------- |
| `StreamCreateOrUpdate(ctx, config)`        | Create a stream, or change it to agree with the configuration  |
| `ConsumerCreateOrUpdate(ctx, stream, cfg)` | Create a durable consumer on a stream, or change it            |
| `ConsumerInfo(ctx, stream, name)`          | Return the configuration and the current state of a consumer   |
| `ConsumerDelete(ctx, stream, name)`        | Delete a consumer from a stream                                |
| `StreamInfo(ctx, name)`                    | Return the configuration and the current state of a stream     |
| `StreamLastMsg(ctx, name, subject)`        | Return the last message on a subject                           |
| `StreamRead(ctx, name, from, count)`       | Read up to `count` messages in order, from the sequence `from` |
| `StreamPurgeSubject(ctx, name, subject)`   | Remove each message of a subject from a stream                 |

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
- `ConsumerInfo` and `ConsumerDelete` return an error that wraps
  `jetstream.ErrConsumerNotFound` when the consumer is not there. Use
  `errors.Is` to find it.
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
