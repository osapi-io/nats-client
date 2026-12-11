# Documentation

This is the reference documentation for `nats-client`. The programs that you can
run are in [`examples/`](../examples). The setup and the conventions for
contributors are in [CONTRIBUTING.md](../CONTRIBUTING.md).

| Document                                       | Covers                                                  |
| ---------------------------------------------- | ------------------------------------------------------- |
| [client/README.md](client/README.md)           | Package overview, options, and quick start              |
| [client/connection.md](client/connection.md)   | Connection, authentication types, and lifecycle         |
| [client/kv.md](client/kv.md)                   | Key-value bucket operations                             |
| [client/objectstore.md](client/objectstore.md) | Object Store buckets for large blobs                    |
| [client/stream.md](client/stream.md)           | Streams, their durable consumers, and reads of a stream |
| [client/messaging.md](client/messaging.md)     | Publish, subscribe, consume, and message handlers       |
| [client/telemetry.md](client/telemetry.md)     | OpenTelemetry spans and metrics for each call           |
