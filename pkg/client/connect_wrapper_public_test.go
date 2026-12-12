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

package client_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/suite"

	"github.com/osapi-io/nats-client/pkg/client"
)

type ConnectWrapperPublicTestSuite struct {
	suite.Suite

	srv  *server.Server
	url  string
	conn *client.NATSConnWrapper
}

func (s *ConnectWrapperPublicTestSuite) SetupSubTest() {
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1})
	s.Require().NoError(err)
	srv.Start()
	s.Require().True(srv.ReadyForConnections(5 * time.Second))
	s.T().Cleanup(srv.Shutdown)

	s.srv = srv
	s.url = srv.ClientURL()
	s.conn = &client.NATSConnWrapper{}
	_, err = s.conn.Connect(s.url)
	s.Require().NoError(err)
	s.T().Cleanup(s.conn.Close)
}

func (s *ConnectWrapperPublicTestSuite) TestConnect() {
	tests := []struct {
		name         string
		url          func() string
		validateFunc func(w *client.NATSConnWrapper, conn *nats.Conn, err error)
	}{
		{
			name: "keeps the connection that it returns",
			url:  func() string { return s.url },
			validateFunc: func(w *client.NATSConnWrapper, conn *nats.Conn, err error) {
				s.Require().NoError(err)
				s.T().Cleanup(conn.Close)
				s.True(conn.IsConnected())
				s.Same(conn, w.Conn)
			},
		},
		{
			name: "keeps no connection when no server answers",
			url:  func() string { return "nats://127.0.0.1:1" },
			validateFunc: func(w *client.NATSConnWrapper, conn *nats.Conn, err error) {
				s.ErrorIs(err, nats.ErrNoServers)
				s.Nil(conn)
				s.Nil(w.Conn)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			w := &client.NATSConnWrapper{}
			conn, err := w.Connect(tc.url())

			tc.validateFunc(w, conn, err)
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestConnectedURLRedacted() {
	tests := []struct {
		name         string
		conn         func() *client.NATSConnWrapper
		validateFunc func(got string)
	}{
		{
			name: "returns the URL of the server",
			conn: func() *client.NATSConnWrapper { return s.conn },
			validateFunc: func(got string) {
				s.Equal(s.url, got)
			},
		},
		{
			name: "is empty before Connect",
			conn: func() *client.NATSConnWrapper { return &client.NATSConnWrapper{} },
			validateFunc: func(got string) {
				s.Empty(got)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.validateFunc(tc.conn().ConnectedURLRedacted())
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestConnectedServerName() {
	tests := []struct {
		name         string
		conn         func() *client.NATSConnWrapper
		validateFunc func(got string)
	}{
		{
			name: "returns the name of the server",
			conn: func() *client.NATSConnWrapper { return s.conn },
			validateFunc: func(got string) {
				s.Equal(s.srv.Name(), got)
			},
		},
		{
			name: "is empty before Connect",
			conn: func() *client.NATSConnWrapper { return &client.NATSConnWrapper{} },
			validateFunc: func(got string) {
				s.Empty(got)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.validateFunc(tc.conn().ConnectedServerName())
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestConnectedServerID() {
	tests := []struct {
		name         string
		conn         func() *client.NATSConnWrapper
		validateFunc func(got string)
	}{
		{
			name: "returns the ID of the server",
			conn: func() *client.NATSConnWrapper { return s.conn },
			validateFunc: func(got string) {
				s.Equal(s.srv.ID(), got)
			},
		},
		{
			name: "is empty before Connect",
			conn: func() *client.NATSConnWrapper { return &client.NATSConnWrapper{} },
			validateFunc: func(got string) {
				s.Empty(got)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.validateFunc(tc.conn().ConnectedServerID())
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestConnectedAddr() {
	tests := []struct {
		name         string
		conn         func() *client.NATSConnWrapper
		validateFunc func(got string)
	}{
		{
			name: "returns the address of the server",
			conn: func() *client.NATSConnWrapper { return s.conn },
			validateFunc: func(got string) {
				s.Equal(s.srv.Addr().String(), got)
			},
		},
		{
			name: "is empty before Connect",
			conn: func() *client.NATSConnWrapper { return &client.NATSConnWrapper{} },
			validateFunc: func(got string) {
				s.Empty(got)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.validateFunc(tc.conn().ConnectedAddr())
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestConnectedServerVersion() {
	tests := []struct {
		name         string
		conn         func() *client.NATSConnWrapper
		validateFunc func(got string)
	}{
		{
			name: "returns the version of the server",
			conn: func() *client.NATSConnWrapper { return s.conn },
			validateFunc: func(got string) {
				s.Equal(server.VERSION, got)
			},
		},
		{
			name: "is empty before Connect",
			conn: func() *client.NATSConnWrapper { return &client.NATSConnWrapper{} },
			validateFunc: func(got string) {
				s.Empty(got)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.validateFunc(tc.conn().ConnectedServerVersion())
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestDiscoveredServers() {
	tests := []struct {
		name         string
		validateFunc func(got []string)
	}{
		{
			name: "is empty for a server with no cluster",
			validateFunc: func(got []string) {
				s.Empty(got)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.validateFunc(s.conn.DiscoveredServers())
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestQueueSubscribe() {
	tests := []struct {
		name         string
		queues       []string
		validateFunc func(received <-chan string)
	}{
		{
			name:   "gives a message to one member of a queue",
			queues: []string{"a", "a"},
			validateFunc: func(received <-chan string) {
				s.Len(received, 1)
			},
		},
		{
			name:   "gives a message to each queue",
			queues: []string{"a", "b"},
			validateFunc: func(received <-chan string) {
				s.Require().Len(received, 2)
				s.ElementsMatch([]string{"a", "b"}, []string{<-received, <-received})
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			received := make(chan string, len(tc.queues))
			subs := make([]*nats.Subscription, 0, len(tc.queues))
			for _, queue := range tc.queues {
				sub, err := s.conn.QueueSubscribe(
					"x.live",
					queue,
					func(*nats.Msg) { received <- queue },
				)
				s.Require().NoError(err)
				subs = append(subs, sub)
			}

			s.Require().NoError(s.conn.PublishMsg(&nats.Msg{Subject: "x.live"}))
			// A drained subscription ran its handler for each message that
			// the server gave it, so the count is final.
			s.Require().NoError(s.conn.Conn.Flush())
			for _, sub := range subs {
				closed := sub.StatusChanged(nats.SubscriptionClosed)
				s.Require().NoError(sub.Drain())
				<-closed
			}

			tc.validateFunc(received)
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestPublishMsg() {
	tests := []struct {
		name         string
		msg          *nats.Msg
		validateFunc func(received <-chan *nats.Msg, err error)
	}{
		{
			name: "sends the data and the headers",
			msg: &nats.Msg{
				Subject: "x.live",
				Data:    []byte("body"),
				Header:  nats.Header{"Trace": {"id"}},
			},
			validateFunc: func(received <-chan *nats.Msg, err error) {
				s.Require().NoError(err)
				select {
				case msg := <-received:
					s.Equal("body", string(msg.Data))
					s.Equal("id", msg.Header.Get("Trace"))
				case <-time.After(5 * time.Second):
					s.Fail("no message arrived")
				}
			},
		},
		{
			name: "refuses a message with no subject",
			msg:  &nats.Msg{},
			validateFunc: func(_ <-chan *nats.Msg, err error) {
				s.ErrorIs(err, nats.ErrBadSubject)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			received := make(chan *nats.Msg, 1)
			_, err := s.conn.Subscribe("x.live", func(msg *nats.Msg) { received <- msg })
			s.Require().NoError(err)

			tc.validateFunc(received, s.conn.PublishMsg(tc.msg))
		})
	}
}

func (s *ConnectWrapperPublicTestSuite) TestRequestMsgWithContext() {
	tests := []struct {
		name         string
		subject      string
		canceled     bool
		validateFunc func(reply *nats.Msg, err error)
	}{
		{
			name:    "returns the reply",
			subject: "x.echo",
			validateFunc: func(reply *nats.Msg, err error) {
				s.Require().NoError(err)
				s.Equal("ping", string(reply.Data))
			},
		},
		{
			name:    "returns the error when nobody answers",
			subject: "x.nobody",
			validateFunc: func(reply *nats.Msg, err error) {
				s.ErrorIs(err, nats.ErrNoResponders)
				s.Nil(reply)
			},
		},
		{
			name:     "returns the error of a canceled context",
			subject:  "x.echo",
			canceled: true,
			validateFunc: func(reply *nats.Msg, err error) {
				s.ErrorIs(err, context.Canceled)
				s.Nil(reply)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			_, err := s.conn.Subscribe(
				"x.echo",
				func(msg *nats.Msg) { s.NoError(msg.Respond(msg.Data)) },
			)
			s.Require().NoError(err)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if tc.canceled {
				cancel()
			}

			tc.validateFunc(s.conn.RequestMsgWithContext(
				ctx,
				&nats.Msg{Subject: tc.subject, Data: []byte("ping")},
			))
		})
	}
}

func TestConnectWrapperPublicTestSuite(t *testing.T) {
	suite.Run(t, new(ConnectWrapperPublicTestSuite))
}
