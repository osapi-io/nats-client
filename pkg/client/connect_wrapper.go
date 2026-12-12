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

	"github.com/nats-io/nats.go"
)

// NATSConnector defines an interface for managing a NATS connection.
type NATSConnector interface {
	Close()
	ConnectedURLRedacted() string
	ConnectedServerName() string
	ConnectedServerID() string
	ConnectedAddr() string
	ConnectedServerVersion() string
	DiscoveredServers() []string
	Connect(url string, opts ...nats.Option) (*nats.Conn, error)
	Subscribe(subject string, handler nats.MsgHandler) (*nats.Subscription, error)
	QueueSubscribe(subject, queue string, handler nats.MsgHandler) (*nats.Subscription, error)
	PublishMsg(msg *nats.Msg) error
	RequestMsgWithContext(ctx context.Context, msg *nats.Msg) (*nats.Msg, error)
}

// NATSConnWrapper is a concrete implementation of NATSConnector, wrapping a *nats.Conn.
type NATSConnWrapper struct {
	Conn *nats.Conn
}

// Close wraps the Close method of nats.Conn.
func (n *NATSConnWrapper) Close() {
	n.Conn.Close()
}

// ConnectedURLRedacted wraps the ConnectedUrlRedacted method of nats.Conn:
// the URL of the server, with no password. It is empty when not connected.
func (n *NATSConnWrapper) ConnectedURLRedacted() string {
	return n.Conn.ConnectedUrlRedacted()
}

// ConnectedServerName wraps the ConnectedServerName method of nats.Conn. It
// is empty when not connected.
func (n *NATSConnWrapper) ConnectedServerName() string {
	return n.Conn.ConnectedServerName()
}

// ConnectedServerID wraps the ConnectedServerId method of nats.Conn. It is
// empty when not connected.
func (n *NATSConnWrapper) ConnectedServerID() string {
	return n.Conn.ConnectedServerId()
}

// ConnectedAddr wraps the ConnectedAddr method of nats.Conn: the IP address
// and the port of the server. It is empty when not connected.
func (n *NATSConnWrapper) ConnectedAddr() string {
	return n.Conn.ConnectedAddr()
}

// ConnectedServerVersion wraps the ConnectedServerVersion method of
// nats.Conn. It is empty before Connect.
func (n *NATSConnWrapper) ConnectedServerVersion() string {
	return n.Conn.ConnectedServerVersion()
}

// DiscoveredServers wraps the DiscoveredServers method of nats.Conn: the URLs
// of the other servers that the server announced. Call it after Connect.
func (n *NATSConnWrapper) DiscoveredServers() []string {
	return n.Conn.DiscoveredServers()
}

// Connect establishes a connection to the NATS server with the given URL and options.
func (n *NATSConnWrapper) Connect(
	url string,
	opts ...nats.Option,
) (*nats.Conn, error) {
	conn, err := nats.Connect(url, opts...)
	if err != nil {
		return nil, err
	}
	n.Conn = conn
	return conn, nil
}

// Subscribe wraps the Subscribe method of nats.Conn.
func (n *NATSConnWrapper) Subscribe(
	subject string,
	handler nats.MsgHandler,
) (*nats.Subscription, error) {
	return n.Conn.Subscribe(subject, handler)
}

// QueueSubscribe wraps the QueueSubscribe method of nats.Conn.
func (n *NATSConnWrapper) QueueSubscribe(
	subject, queue string,
	handler nats.MsgHandler,
) (*nats.Subscription, error) {
	return n.Conn.QueueSubscribe(subject, queue, handler)
}

// PublishMsg wraps the PublishMsg method of nats.Conn, which sends the
// headers of the message too.
func (n *NATSConnWrapper) PublishMsg(
	msg *nats.Msg,
) error {
	return n.Conn.PublishMsg(msg)
}

// RequestMsgWithContext wraps the RequestMsgWithContext method of nats.Conn.
func (n *NATSConnWrapper) RequestMsgWithContext(
	ctx context.Context,
	msg *nats.Msg,
) (*nats.Msg, error) {
	return n.Conn.RequestMsgWithContext(ctx, msg)
}
