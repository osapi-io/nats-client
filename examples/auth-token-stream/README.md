# NATS streams with token authentication

This example creates streams and consumers in NATS. It connects with
`TokenAuth`: a [token] that the server checks, or that its auth callout checks.

## Usage

Start a server with JetStream and the token:

```bash
$ nats-server -js --auth mytoken
```

Run the client:

```bash
$ go run main.go
```

Get the stream information:

```bash
$ nats --server nats://mytoken@localhost:4222 s info STREAM2
```

Get the consumer information:

```bash
$ nats --server nats://mytoken@localhost:4222 c info STREAM2 consumer3
$ nats --server nats://mytoken@localhost:4222 c info STREAM2 consumer4
```

[token]: https://docs.nats.io/running-a-nats-service/configuration/securing_nats/auth_intro/tokens
