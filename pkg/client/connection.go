// Copyright (c) 2026 John Dewey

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
	"errors"
	"net/url"
	"strings"
	"sync"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// ErrNotConnected is the error of a call before Connect, or after Close.
var ErrNotConnected = errors.New("not connected: call Connect first")

// JetStream returns the JetStream API of the connection, for a call that this
// client does not wrap, or ErrNotConnected.
func (c *Client) JetStream() (jetstream.JetStream, error) {
	c.mu.RLock()
	js := c.js
	c.mu.RUnlock()
	if js == nil {
		return nil, ErrNotConnected
	}

	return js, nil
}

// withConn runs fn on the connection while Close and Connect wait, or returns
// ErrNotConnected.
func (c *Client) withConn(
	fn func(NATSConnector) error,
) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.js == nil || c.NC == nil {
		return ErrNotConnected
	}

	return fn(c.NC)
}

// remember stores handle as the handle of name in handles, only while js is
// still the JetStream of the connection. A call that took js before a Close
// and finished after the next Connect does not keep a handle of the closed
// connection.
func (c *Client) remember(
	handles *sync.Map,
	js jetstream.JetStream,
	name string,
	handle any,
) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.js == js {
		handles.Store(name, handle)
	}
}

// gone reports whether err says that a bucket or a stream is not on the
// server, or that the connection of its handle closed.
func gone(
	err error,
) bool {
	return errors.Is(err, nats.ErrConnectionClosed) ||
		errors.Is(err, jetstream.ErrBucketNotFound) ||
		errors.Is(err, jetstream.ErrStreamNotFound) ||
		errors.Is(err, jetstream.ErrNoStreamResponse)
}

// forget drops the handle of name from handles when err says that it is gone,
// so that the next call asks the server again, and returns err.
func forget(
	handles *sync.Map,
	name string,
	err error,
) error {
	if gone(err) {
		handles.Delete(name)
	}

	return err
}

// Close closes the underlying NATS connection, and forgets the handles of the
// buckets, streams and consumers. Connect can then connect again. A call that runs while
// the client closes returns its result or ErrNotConnected.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancelDial != nil {
		// A Connect dials. It closes the connection that the dial makes.
		c.cancelDial()

		return
	}
	if c.NC != nil {
		c.NC.Close()
	}
	c.js = nil
	c.forgetHandles()
}

// forgetHandles drops the handle of each bucket, stream and consumer, so that
// the next call asks the server again.
func (c *Client) forgetHandles() {
	c.kvs.Clear()
	c.objectStores.Clear()
	c.streams.Clear()
	c.consumers.Clear()
}

// Connection returns the state of the connection: the server that the client
// is on, the other servers that it announced, and the time of the last
// reconnect. Before Connect, after Close and during a reconnect, the fields
// of the server are empty, as nats.go gives them. No URL has a user part.
func (c *Client) Connection() Connection {
	var conn Connection
	if c.opts != nil {
		conn.Configured = configured(c.opts)
	}
	if at := c.reconnectedAt.Load(); at != nil {
		conn.ReconnectedAt = *at
	}
	//nolint:errcheck // its only error is no connection, which leaves the fields of the server empty
	_ = c.withConn(func(nc NATSConnector) error {
		conn.URL = withoutUser(nc.ConnectedURLRedacted())
		conn.ServerName = nc.ConnectedServerName()
		conn.ServerID = nc.ConnectedServerID()
		conn.Addr = nc.ConnectedAddr()
		conn.Version = nc.ConnectedServerVersion()
		known := nc.DiscoveredServers()
		conn.Known = make([]string, len(known))
		for i, u := range known {
			conn.Known[i] = withoutUser(u)
		}

		return nil
	})

	return conn
}

// configured is each URL of opts, with no user part.
func configured(
	opts *Options,
) []string {
	urls := make([]string, len(opts.URLs))
	for i, u := range opts.URLs {
		urls[i] = withoutUser(u)
	}

	return urls
}

// withoutUser returns raw with no user part: no user, no password and no
// token. ConnectedUrlRedacted of nats.go hides only a password, and nats.go
// reads a user with no password as a token. A raw that does not parse loses
// each character up to its last '@'.
func withoutUser(
	raw string,
) string {
	if u, err := url.Parse(raw); err == nil {
		u.User = nil

		return u.String()
	}

	return raw[strings.LastIndex(raw, "@")+1:]
}
