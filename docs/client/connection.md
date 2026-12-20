# Connection management

The client connects to one of the NATS servers of `Options.URLs`. You select the
authentication type.

## Methods

| Method         | Description                                              |
| -------------- | -------------------------------------------------------- |
| `Connect()`    | Open the connection to NATS and make a JetStream handle  |
| `Close()`      | Close the NATS connection, and forget the handles        |
| `Connection()` | The server that the client is on, and the last reconnect |

## Usage

```go
// No authentication
c := client.New(logger, &client.Options{
    URLs: []string{"nats://localhost:4222"},
    Name: "my-app",
})

// Username/password authentication
c := client.New(logger, &client.Options{
    URLs: []string{"nats://localhost:4222"},
    Name: "my-app",
    Auth: client.AuthOptions{
        AuthType: client.UserPassAuth,
        Username: "osapi",
        Password: "secret",
    },
})

// NKey authentication
c := client.New(logger, &client.Options{
    URLs: []string{"nats://localhost:4222"},
    Name: "my-app",
    Auth: client.AuthOptions{
        AuthType: client.NKeyAuth,
        NKeyFile: "/path/to/seed.nk",
    },
})

// Credentials file authentication, for a server in operator (JWT) mode
c := client.New(logger, &client.Options{
    URLs: []string{"nats://localhost:4222"},
    Name: "my-app",
    Auth: client.AuthOptions{
        AuthType:  client.CredsAuth,
        CredsFile: "/path/to/user.creds",
    },
})

// Credentials in memory, for creds that are not in a file
c := client.New(logger, &client.Options{
    URLs: []string{"nats://localhost:4222"},
    Name: "my-app",
    Auth: client.AuthOptions{
        AuthType: client.CredsAuth,
        Creds:    creds,
    },
})

// Token authentication, such as for a server whose auth callout checks it
c := client.New(logger, &client.Options{
    URLs: []string{"nats://localhost:4222"},
    Name: "my-app",
    Auth: client.AuthOptions{
        AuthType: client.TokenAuth,
        Token:    token,
    },
})

// TLS, with any of the modes above: the roots to trust, and a client
// certificate when the server asks for one
c := client.New(logger, &client.Options{
    URLs: []string{"tls://nats.example.com:4222"},
    Name: "my-app",
    TLS:  &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
})

if err := c.Connect(ctx); err != nil {
    log.Fatal(err)
}
defer c.Close()
```

## The servers

`Options.URLs` is a list of servers, each a URL with its scheme: `nats://` or
`tls://`. `Connect` gives the list to nats.go as one list. nats.go connects to
one of the servers, in a random order. It then adds the servers that the cluster
announces, and connects to one of them when the connection drops. Give each
server of a cluster that you know:

```go
c := client.New(logger, &client.Options{
    URLs: []string{
        "nats://nats-1.example.com:4222",
        "nats://nats-2.example.com:4222",
        "nats://nats-3.example.com:4222",
    },
})
```

`Connect` refuses an empty list with `ErrNoURLs`, unless
`Options.InProcessServer` is set. Give the credentials in `Options.Auth`, not in
a URL. With `Options.TLS`, the client uses TLS with each server, also for a
`nats://` URL.

## A server in the process

`Options.InProcessServer` connects to a server in the same process, in memory,
in place of `Options.URLs`. Use it for a server with no listener, such as a
nats-server with `DontListen`:

```go
c := client.New(logger, &client.Options{
    InProcessServer: srv,
    Auth: client.AuthOptions{
        AuthType: client.UserPassAuth,
        Username: "osapi",
        Password: "secret",
    },
})
```

## The inbox

`Options.InboxPrefix` starts the subject of each inbox of the connection: the
reply subject of each request, and each inbox that nats.go makes. Empty keeps
the prefix of nats.go, `_INBOX`. Give a prefix with no wildcard and no dot at
its end. A server can then let each user subscribe to its own inbox only:

```go
c := client.New(logger, &client.Options{
    URLs:        []string{"nats://nats.example.com:4222"},
    InboxPrefix: "_INBOX_agent_web-01",
})
```

## When the connection drops

The client tries to connect again, forever by default, `DefaultReconnectWait` (2
s) apart. `Options.Reconnect` changes this:

| Field               | Zero value                  | Does                                                  |
| ------------------- | --------------------------- | ----------------------------------------------------- |
| `MaxAttempts`       | try forever                 | The tries in a row, after which the connection closes |
| `Wait`              | `DefaultReconnectWait`, 2 s | The time between two tries                            |
| `RetryFirstConnect` | off                         | `Connect` succeeds with no server, and tries again    |

```go
// A process that runs for a long time, and can start before the server
c := client.New(logger, &client.Options{
    URLs: []string{"nats://nats.example.com:4222"},
    Reconnect: client.ReconnectOptions{RetryFirstConnect: true},
})
```

The client logs each drop, each reconnect, the close of the connection and each
error that the server sends, such as a permissions violation, with its logger.
`Refusal` also gives a refused subscription ([Messaging](messaging.md)). A
credentials file is read again at each reconnect. Thus a renewed file is used at
the next reconnect. `Creds` in memory is read at each reconnect too, so keep it
while the client is connected.

Leave `RetryFirstConnect` off for a command that runs one time. Then `Connect`
returns the error of the first try, such as a wrong address or a refused
credential, and does not wait.

## The server that the client is on

`Connection()` returns the state of the connection as one value, a `Connection`:

| Field           | Has                                                     |
| --------------- | ------------------------------------------------------- |
| `Configured`    | Each URL of `Options.URLs`                              |
| `URL`           | The URL of the server that the client is on             |
| `ServerName`    | The name of that server                                 |
| `ServerID`      | The ID of that server                                   |
| `Addr`          | The IP address and the port of that server              |
| `Version`       | The version of that server                              |
| `Known`         | The URLs of the other servers that the server announced |
| `ReconnectedAt` | The time of the last reconnect, zero before the first   |

Before `Connect`, after `Close` and during a reconnect, the fields of the server
are empty. No URL has a user part: no user, no password and no token. `Known`
has URLs, not names, because a server announces the client URLs of the other
members of its cluster, not their names.

## Behavior to know

- A call before `Connect`, or after `Close`, returns `ErrNotConnected`. This
  includes `PublishCore`, `Request`, `Respond`, `Subscribe` and
  `QueueSubscribe`. The fields of the server in `Connection()` are empty then.
- A call can run while another goroutine calls `Close` or `Connect`. It returns
  its result or `ErrNotConnected`.
- A second `Connect` without a `Close` between returns `ErrConnected`. So does a
  `Connect` while a first `Connect` dials.
- `Connect` on a client that `New` made with nil options returns `ErrNoOptions`.
  A nil logger in `New` is `slog.Default()`. `Connect` with no URL in
  `Options.URLs` and no `Options.InProcessServer` returns `ErrNoURLs`.
- When JetStream fails to start, `Connect` closes the connection that it made,
  so that the connection does not keep reconnecting.
- `Close` forgets the handle of each bucket and stream. A bucket or a stream
  that the server says is gone, or a handle whose connection closed, is also
  forgotten, so the next call asks the server again. A call that finishes after
  a `Close` and the next `Connect` keeps no handle of the old connection.
- `Connect` clears the seed bytes of the nkey file after it parses them.
- `CredsAuth` needs `CredsFile` or `Creds`. `Connect` refuses the two together.
- The logs of the client name the auth type, and each URL with no user part.
  They do not have the password, the token or the credentials.
- The deadline of the ctx that `Connect` gets is the dial timeout of each
  server. A ctx that ended before the dial, or while it ran, ends `Connect` at
  once with the error of the ctx, and leaves no connection. A connection that
  the dial makes after that is closed. A `Close` while `Connect` dials ends it
  in the same way.
- `Connect` does not hold the lock of the client while it dials. Thus `Close`
  and the other calls do not wait for a dial.
- The end of the ctx that `Subscribe` or `QueueSubscribe` gets unsubscribes.
  `PublishCore` with a ctx that ended publishes nothing.
- `JetStream` returns the JetStream API of the connection, for a call that the
  client does not wrap, or `ErrNotConnected`.
- An IPv6 address goes in brackets in its URL, such as `nats://[::1]:4222`.
