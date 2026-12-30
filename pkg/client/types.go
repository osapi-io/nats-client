// Copyright (c) 2025 John Dewey

// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to
// deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
// sell copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:

// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.

// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER
// DEALINGS IN THE SOFTWARE.

package client

import (
	"context"
	"crypto/tls"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// AuthType defines the different authentication methods supported by the client.
type AuthType int

const (
	// NoAuth represents a connection with no authentication.
	NoAuth AuthType = iota
	// UserPassAuth represents authentication using a username and password.
	UserPassAuth
	// NKeyAuth represents authentication using NATS NKEYs (Ed25519 public-private key pairs).
	NKeyAuth
	// CredsAuth represents authentication with a NATS credentials file: a user
	// JWT signed by an account, and the user's NKEY seed. It is how a client
	// joins a NATS server running in operator (decentralized JWT) mode.
	CredsAuth
	// TokenAuth represents authentication with a token, such as one that the
	// auth callout of the server checks.
	TokenAuth
)

// Options holds the configuration for connecting to a NATS server,
// including connection details and authentication settings.
type Options struct {
	// URLs are the servers of the connection, each a URL with its scheme,
	// such as nats://nats.example.com:4222. nats.go connects to one of them,
	// in a random order, and adds the servers that the cluster announces.
	// Connect refuses an empty list, unless InProcessServer is set. Give the
	// credentials in Auth, not in a URL.
	URLs []string
	// InProcessServer is a server in this process, such as a nats-server
	// with no listener. Connect connects to it in memory, and does not use
	// URLs.
	InProcessServer nats.InProcessConnProvider
	// Auth contains authentication settings for connecting to the NATS server.
	Auth AuthOptions
	// Name is a human-readable name for this client connection.
	Name string
	// TLS makes the connection use TLS, with this config: the roots it
	// trusts, a client certificate, the server name. Nil connects in plain
	// text, as before.
	TLS *tls.Config
	// Telemetry makes OpenTelemetry spans and metrics for each call to NATS
	// that the client makes. A span is made only inside a trace that the
	// caller started; a metric is recorded for each call. Off by default.
	// See docs/client/telemetry.md.
	Telemetry bool
	// TracerProvider makes the spans when Telemetry is on. Nil uses the
	// global provider of the application.
	TracerProvider trace.TracerProvider
	// MeterProvider records the metrics when Telemetry is on. Nil uses the
	// global provider of the application.
	MeterProvider metric.MeterProvider
	// Reconnect is what the client does when the connection drops. Its zero
	// value tries again forever, DefaultReconnectWait apart.
	Reconnect ReconnectOptions
	// InboxPrefix starts the subject of each inbox of the connection: the
	// reply subject of each request, and each subject that nats.go makes
	// with NewInbox. It has no wildcard and no dot at its end. Empty keeps
	// the prefix of nats.go, _INBOX.
	InboxPrefix string
}

// ReconnectOptions is the reconnect policy of a Client. The client logs each
// disconnect, each reconnect, the close of the connection, and each error
// that the server sends, through its logger.
type ReconnectOptions struct {
	// MaxAttempts is the number of tries in a row after a drop. After them
	// the client closes the connection, and each call fails. Zero tries
	// forever, which is right for a process that runs for a long time.
	MaxAttempts int
	// Wait is the time between two tries. Zero is DefaultReconnectWait.
	Wait time.Duration
	// RetryFirstConnect makes Connect succeed when the server is not there
	// yet, and try in the background as after a drop. A call before the
	// connection is up waits or fails as after a drop. Without it, Connect
	// returns the error of the first try, which a command that runs one
	// time wants.
	RetryFirstConnect bool
}

// DefaultReconnectWait is the Wait of a ReconnectOptions that has none.
const DefaultReconnectWait = 2 * time.Second

// AuthOptions holds authentication-related settings for connecting to NATS.
type AuthOptions struct {
	// AuthType specifies the authentication method to use (NoAuth, UserPassAuth,
	// NKeyAuth, CredsAuth, or TokenAuth).
	AuthType AuthType
	// Username is required for UserPassAuth and represents the NATS username.
	Username string
	// Password is required for UserPassAuth and represents the NATS password.
	Password string
	// NKeyFile is required for NKeyAuth and specifies the path to the NKEY private seed file.
	// This file should contain an Ed25519 private key (starting with "S").
	NKeyFile string
	// CredsFile is, for CredsAuth, the path to a NATS credentials file, such
	// as one `nsc generate creds` writes. CredsAuth needs CredsFile or Creds.
	CredsFile string
	// Creds is, for CredsAuth, the content of a credentials file, for creds
	// that are not in a file. The client reads it at each connect, so keep it
	// while the client is connected.
	Creds []byte
	// Token is required for TokenAuth.
	Token string
}

// Connection is the state of the connection of a Client, which
// Client.Connection returns. No URL has a user or a password. Before
// Connect, after Close and during a reconnect, the fields of the server are
// empty.
type Connection struct {
	// Configured has each URL of the Options.
	Configured []string
	// URL is the URL of the server that the client is on.
	URL string
	// ServerName is the name of that server.
	ServerName string
	// ServerID is the ID of that server.
	ServerID string
	// Addr is the IP address and the port of that server.
	Addr string
	// Version is the version of that server.
	Version string
	// Known has the URLs of the other servers that the server announced, such
	// as the other members of its cluster.
	Known []string
	// ReconnectedAt is the time of the last reconnect, zero before the first.
	ReconnectedAt time.Time
}

// Client provides an implementation for interacting with an embedded NATS server.
type Client struct {
	logger *slog.Logger
	// tel makes the spans and metrics of the client, or is nil when
	// Options.Telemetry is off.
	tel *telemetry
	// kvs, objectStores and streams hold a handle for each bucket and stream
	// by name, so that a call by name does not ask the server for the handle
	// each time. consumers holds the handle of each consumer that
	// ConsumerFetch pulls from, by <stream>.<consumer>: the handle keeps the
	// pin of a pinned_client priority group.
	kvs          sync.Map
	objectStores sync.Map
	streams      sync.Map
	consumers    sync.Map
	// mu guards js against Connect and Close, so that a call that runs
	// while the client closes reads it once and does not race.
	mu sync.RWMutex

	// NC is the connection. Set it before Connect, such as to a mock in a
	// test, and do not change it while the client is connected.
	NC NATSConnector
	// js is the JetStream API of the connection, or nil when the client is
	// not connected. JetStream reads it.
	js jetstream.JetStream
	// cancelDial ends the dial of a Connect that runs, or is nil when no
	// Connect dials. Close calls it.
	cancelDial context.CancelFunc
	// opts are the options that New was given.
	opts *Options
	// keyPair is the nkey of NKeyAuth, which tests set in place of the file.
	keyPair nkeys.KeyPair
	// reconnectedAt is the time of the last reconnect, which the reconnect
	// handler keeps, or nil before the first. nats.go keeps no time.
	reconnectedAt atomic.Pointer[time.Time]
	// refusals holds the error of each subject whose subscription the server
	// refused since the last subscribe to it, by subject.
	refusals sync.Map
}
