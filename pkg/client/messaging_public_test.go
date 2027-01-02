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
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/suite"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"

	"github.com/osapi-io/nats-client/pkg/client"
	"github.com/osapi-io/nats-client/pkg/client/mocks"
)

type MessagingPublicTestSuite struct {
	suite.Suite

	ctrl   *gomock.Controller
	js     *mocks.MockJetStream
	nc     *mocks.MockNATSConnector
	client *client.Client
	ctx    context.Context
	// started is signalled when a mock call begins, for a row that acts
	// while the call waits.
	started chan struct{}
}

func (s *MessagingPublicTestSuite) SetupTest() {
	s.ctrl = gomock.NewController(s.T())
	s.js = mocks.NewMockJetStream(s.ctrl)
	s.nc = mocks.NewMockNATSConnector(s.ctrl)
	s.client = client.New(slog.Default(), &client.Options{})
	client.SetJetStream(s.client, s.js)
	s.client.NC = s.nc
	s.ctx = context.Background()
	s.started = make(chan struct{}, 1)
}

func (s *MessagingPublicTestSuite) SetupSubTest() {
	s.SetupTest()
}

func (s *MessagingPublicTestSuite) TestPublish() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "publishes the data to the subject",
			validateFunc: func() {
				s.js.EXPECT().
					PublishMsg(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, msg *nats.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
						s.Equal("jobs.x", msg.Subject)
						s.Equal([]byte("data"), msg.Data)

						return &jetstream.PubAck{}, nil
					})

				s.NoError(s.client.Publish(s.ctx, "jobs.x", []byte("data")))
			},
		},
		{
			name: "when JetStream refuses returns the error",
			validateFunc: func() {
				s.js.EXPECT().PublishMsg(gomock.Any(), gomock.Any()).Return(nil, errBoom)

				s.EqualError(
					s.client.Publish(s.ctx, "jobs.x", nil),
					"failed to publish message to jobs.x: boom",
				)
			},
		},
		{
			name: "before Connect returns an error",
			validateFunc: func() {
				client.SetJetStream(s.client, nil)

				s.ErrorIs(s.client.Publish(s.ctx, "jobs.x", nil), client.ErrNotConnected)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *MessagingPublicTestSuite) TestPublishMsg() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "publishes the message with its headers",
			validateFunc: func() {
				s.js.EXPECT().
					PublishMsg(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, msg *nats.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
						s.Equal("$KV.jobs.a", msg.Subject)
						s.Equal([]byte("data"), msg.Data)
						s.Equal("sub", msg.Header.Get("Nats-Rollup"))

						return &jetstream.PubAck{}, nil
					})

				s.NoError(s.client.PublishMsg(s.ctx, &nats.Msg{
					Subject: "$KV.jobs.a",
					Header:  nats.Header{"Nats-Rollup": {"sub"}},
					Data:    []byte("data"),
				}))
			},
		},
		{
			name: "when the message has no headers publishes it",
			validateFunc: func() {
				s.js.EXPECT().
					PublishMsg(gomock.Any(), gomock.Any()).
					Return(&jetstream.PubAck{}, nil)

				s.NoError(s.client.PublishMsg(s.ctx, &nats.Msg{Subject: "jobs.x"}))
			},
		},
		{
			name: "when JetStream refuses returns the error",
			validateFunc: func() {
				s.js.EXPECT().PublishMsg(gomock.Any(), gomock.Any()).Return(nil, errBoom)

				s.EqualError(
					s.client.PublishMsg(s.ctx, &nats.Msg{Subject: "jobs.x"}),
					"failed to publish message to jobs.x: boom",
				)
			},
		},
		{
			name: "before Connect returns an error",
			validateFunc: func() {
				client.SetJetStream(s.client, nil)

				s.ErrorIs(
					s.client.PublishMsg(s.ctx, &nats.Msg{Subject: "jobs.x"}),
					client.ErrNotConnected,
				)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *MessagingPublicTestSuite) TestPublishCore() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "publishes the data to the subject",
			validateFunc: func() {
				s.nc.EXPECT().PublishMsg(gomock.Any()).DoAndReturn(func(msg *nats.Msg) error {
					s.Equal("enroll.request", msg.Subject)
					s.Equal([]byte("data"), msg.Data)

					return nil
				})

				s.NoError(s.client.PublishCore(s.ctx, "enroll.request", []byte("data")))
			},
		},
		{
			name: "when NATS refuses returns the error",
			validateFunc: func() {
				s.nc.EXPECT().PublishMsg(gomock.Any()).Return(errBoom)

				s.EqualError(
					s.client.PublishCore(s.ctx, "enroll.request", nil),
					"failed to publish to enroll.request: boom",
				)
			},
		},
		{
			name: "before Connect returns ErrNotConnected",
			validateFunc: func() {
				fresh := client.New(slog.New(slog.DiscardHandler), &client.Options{})

				s.ErrorIs(fresh.PublishCore(s.ctx, "enroll.request", nil), client.ErrNotConnected)
			},
		},
		{
			name: "a ctx that ended publishes nothing",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				cancel()

				s.ErrorIs(s.client.PublishCore(ctx, "enroll.request", nil), context.Canceled)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *MessagingPublicTestSuite) TestRespond() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "on a server the reply reaches the requester",
			validateFunc: func() {
				c := s.realClient(io.Discard)
				// The handler runs in a goroutine of nats.go: it sends its
				// error, and the test asserts it.
				responded := make(chan error, 1)
				_, err := c.Subscribe(
					s.ctx,
					"join.request",
					func(ctx context.Context, msg *nats.Msg) {
						responded <- c.Respond(ctx, msg, []byte("ok"))
					},
				)
				s.Require().NoError(err)

				reply, err := c.Request(s.ctx, "join.request", []byte("data"))
				s.Require().NoError(err)
				s.Equal([]byte("ok"), reply.Data)
				s.NoError(<-responded)
			},
		},
		{
			name: "a msg with no reply subject returns ErrMsgNoReply and sends nothing",
			validateFunc: func() {
				err := s.client.Respond(s.ctx, &nats.Msg{Subject: "join.request"}, []byte("ok"))
				s.ErrorIs(err, nats.ErrMsgNoReply)
				s.EqualError(
					err,
					"failed to respond to join.request: nats: message does not have a reply",
				)
			},
		},
		{
			name: "on a server a closed client refuses",
			validateFunc: func() {
				c := s.realClient(io.Discard)
				c.Close()

				err := c.Respond(s.ctx, &nats.Msg{Subject: "x", Reply: "_INBOX.x"}, []byte("ok"))
				s.ErrorIs(err, client.ErrNotConnected)
			},
		},
		{
			name: "on a server the reply has a producer span and carries its trace context",
			validateFunc: func() {
				previous := otel.GetTextMapPropagator()
				otel.SetTextMapPropagator(propagation.TraceContext{})
				defer otel.SetTextMapPropagator(previous)
				spans := tracetest.NewSpanRecorder()
				tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
				srv := startServer(s.T(), &server.Options{Host: "127.0.0.1", Port: -1})
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs:           []string{srv.ClientURL()},
					Telemetry:      true,
					TracerProvider: tp,
				})
				s.Require().NoError(c.Connect(s.ctx))
				s.T().Cleanup(c.Close)
				responded := make(chan error, 1)
				_, err := c.Subscribe(
					s.ctx,
					"join.request",
					func(ctx context.Context, msg *nats.Msg) {
						responded <- c.Respond(ctx, msg, []byte("ok"))
					},
				)
				s.Require().NoError(err)

				ctx, req := tp.Tracer("test").Start(s.ctx, "join")
				reply, err := c.Request(ctx, "join.request", nil)
				req.End()
				s.Require().NoError(err)
				s.NoError(<-responded)

				// The handler ends the span of the reply after the reply is sent.
				respond := func() sdktrace.ReadOnlySpan {
					for _, span := range spans.Ended() {
						if span.Name() == "nats.respond" {
							return span
						}
					}

					return nil
				}
				s.Eventually(func() bool { return respond() != nil }, time.Second, time.Millisecond)
				span := respond()
				s.Equal(trace.SpanKindProducer, span.SpanKind())
				s.Equal(req.SpanContext().TraceID(), span.SpanContext().TraceID())
				s.Equal(
					span.SpanContext().SpanID(),
					trace.SpanContextFromContext(client.MessageContext(s.ctx, reply.Header)).
						SpanID(),
				)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *MessagingPublicTestSuite) TestRequest() {
	tests := []struct {
		name         string
		fresh        bool
		closeDuring  bool
		ctx          func() (context.Context, context.CancelFunc)
		setup        func()
		validateFunc func(*nats.Msg, error)
	}{
		{
			name: "sends the data and returns the reply, within the default timeout",
			ctx:  func() (context.Context, context.CancelFunc) { return s.ctx, func() {} },
			setup: func() {
				s.nc.EXPECT().RequestMsgWithContext(gomock.Any(), gomock.Any()).DoAndReturn(
					func(ctx context.Context, msg *nats.Msg) (*nats.Msg, error) {
						s.Equal("join.request", msg.Subject)
						s.Equal([]byte("data"), msg.Data)
						_, ok := ctx.Deadline()
						s.True(ok)

						return &nats.Msg{Data: []byte("reply")}, nil
					},
				)
			},
			validateFunc: func(m *nats.Msg, err error) {
				s.Require().NoError(err)
				s.Equal([]byte("reply"), m.Data)
			},
		},
		{
			name: "keeps the deadline of ctx",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(s.ctx, time.Minute)
			},
			setup: func() {
				s.nc.EXPECT().RequestMsgWithContext(gomock.Any(), gomock.Any()).DoAndReturn(
					func(ctx context.Context, _ *nats.Msg) (*nats.Msg, error) {
						d, _ := ctx.Deadline()
						s.Greater(time.Until(d), client.DefaultRequestTimeout)

						return &nats.Msg{}, nil
					},
				)
			},
			validateFunc: func(_ *nats.Msg, err error) { s.NoError(err) },
		},
		{
			name: "when NATS gives no reply returns the error",
			ctx:  func() (context.Context, context.CancelFunc) { return s.ctx, func() {} },
			setup: func() {
				s.nc.EXPECT().RequestMsgWithContext(gomock.Any(), gomock.Any()).Return(nil, errBoom)
			},
			validateFunc: func(_ *nats.Msg, err error) {
				s.EqualError(err, "failed to request join.request: boom")
			},
		},
		{
			name: "a ctx that ended sends nothing",
			ctx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(s.ctx)
				cancel()

				return ctx, cancel
			},
			setup:        func() {},
			validateFunc: func(_ *nats.Msg, err error) { s.ErrorIs(err, context.Canceled) },
		},
		{
			name:        "a Close during the wait returns at once and ends the request",
			closeDuring: true,
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(s.ctx, 2*time.Second)
			},
			setup: func() {
				closed := make(chan struct{})
				s.nc.EXPECT().RequestMsgWithContext(gomock.Any(), gomock.Any()).DoAndReturn(
					func(ctx context.Context, _ *nats.Msg) (*nats.Msg, error) {
						s.started <- struct{}{}
						select {
						case <-closed:
							return nil, nats.ErrConnectionClosed
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					},
				)
				s.nc.EXPECT().Close().Do(func() { close(closed) })
			},
			validateFunc: func(_ *nats.Msg, err error) {
				s.ErrorIs(err, nats.ErrConnectionClosed)
			},
		},
		{
			name:         "before Connect returns ErrNotConnected",
			fresh:        true,
			ctx:          func() (context.Context, context.CancelFunc) { return s.ctx, func() {} },
			setup:        func() {},
			validateFunc: func(_ *nats.Msg, err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
	}

	for _, tt := range tests {
		s.Run(tt.name, func() {
			ctx, cancel := tt.ctx()
			defer cancel()
			tt.setup()
			c := s.client
			if tt.fresh {
				c = client.New(slog.New(slog.DiscardHandler), &client.Options{})
			}
			if !tt.closeDuring {
				tt.validateFunc(c.Request(ctx, "join.request", []byte("data")))

				return
			}
			done := make(chan error, 1)
			go func() {
				_, err := c.Request(ctx, "join.request", []byte("data"))
				done <- err
			}()
			<-s.started
			began := time.Now()
			c.Close()
			s.Less(time.Since(began), time.Second)
			tt.validateFunc(nil, <-done)
		})
	}
}

func (s *MessagingPublicTestSuite) TestSubscribe() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "calls the handler for each message",
			validateFunc: func() {
				var deliver nats.MsgHandler
				sub := &nats.Subscription{}
				s.nc.EXPECT().
					Subscribe("enroll.response.x", gomock.Any()).
					DoAndReturn(func(_ string, h nats.MsgHandler) (*nats.Subscription, error) {
						deliver = h
						return sub, nil
					})

				var got *nats.Msg
				gotSub, err := s.client.Subscribe(s.ctx, "enroll.response.x",
					func(ctx context.Context, msg *nats.Msg) {
						s.NotNil(ctx)
						got = msg
					})
				s.Require().NoError(err)
				s.Same(sub, gotSub)

				msg := &nats.Msg{Subject: "enroll.response.x", Data: []byte("ok")}
				deliver(msg)
				s.Same(msg, got)
			},
		},
		{
			name: "a handler that panics does not stop the process",
			validateFunc: func() {
				var deliver nats.MsgHandler
				s.nc.EXPECT().
					Subscribe("x", gomock.Any()).
					DoAndReturn(func(_ string, h nats.MsgHandler) (*nats.Subscription, error) {
						deliver = h
						return &nats.Subscription{}, nil
					})

				_, err := s.client.Subscribe(s.ctx, "x", func(context.Context, *nats.Msg) {
					panic("handler bug")
				})
				s.Require().NoError(err)
				s.NotPanics(func() { deliver(&nats.Msg{Subject: "x"}) })
			},
		},
		{
			name: "when NATS refuses returns the error",
			validateFunc: func() {
				s.nc.EXPECT().Subscribe("x", gomock.Any()).Return(nil, errBoom)

				_, err := s.client.Subscribe(s.ctx, "x", func(context.Context, *nats.Msg) {})
				s.EqualError(err, "failed to subscribe to x: boom")
			},
		},
		{
			name: "before Connect returns ErrNotConnected",
			validateFunc: func() {
				fresh := client.New(slog.New(slog.DiscardHandler), &client.Options{})

				_, err := fresh.Subscribe(s.ctx, "x", func(context.Context, *nats.Msg) {})
				s.ErrorIs(err, client.ErrNotConnected)
			},
		},
		{
			name: "with a ctx that ended subscribes nothing",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				cancel()

				_, err := s.client.Subscribe(ctx, "x", func(context.Context, *nats.Msg) {})
				s.ErrorIs(err, context.Canceled)
				s.EqualError(err, "failed to subscribe to x: context canceled")
			},
		},
		{
			name: "the end of ctx unsubscribes",
			validateFunc: func() {
				logs := &syncBuffer{}
				c := s.realClient(logs)
				ctx, cancel := context.WithCancel(s.ctx)

				sub, err := c.Subscribe(ctx, "x", func(context.Context, *nats.Msg) {})
				s.Require().NoError(err)
				s.True(sub.IsValid())
				cancel()

				s.Eventually(func() bool { return !sub.IsValid() }, time.Second, time.Millisecond)
				s.Contains(logs.String(), "unsubscribing at the end of ctx")
			},
		},
		{
			name: "an unsubscribe by hand stops the unsubscribe at the end of ctx",
			validateFunc: func() {
				logs := &syncBuffer{}
				c := s.realClient(logs)
				ctx, cancel := context.WithCancel(s.ctx)

				sub, err := c.Subscribe(ctx, "x", func(context.Context, *nats.Msg) {})
				s.Require().NoError(err)
				s.Require().NoError(sub.Unsubscribe())
				// NATS runs the closed handler in the goroutine of the
				// subscription, after the unsubscribe returns.
				s.Eventually(func() bool {
					return strings.Contains(
						logs.String(),
						"subscription closed before the end of ctx",
					)
				}, time.Second, time.Millisecond)
				cancel()

				// The watch of ctx stopped with the subscription, so the end of
				// ctx runs nothing.
				s.Never(func() bool {
					return strings.Contains(logs.String(), "unsubscribing at the end of ctx")
				}, 200*time.Millisecond, 5*time.Millisecond)
			},
		},
		{
			name: "on a server the end of ctx unsubscribes",
			validateFunc: func() {
				c := connectJetStream(s.T())
				ctx, cancel := context.WithCancel(context.Background())
				sub, err := c.Subscribe(ctx, "x.ctx", func(context.Context, *nats.Msg) {})
				s.Require().NoError(err)
				s.True(sub.IsValid())

				cancel()
				s.Eventually(
					func() bool { return !sub.IsValid() },
					2*time.Second,
					10*time.Millisecond,
				)
			},
		},
		{
			name: "on a server the subscription stays while ctx is live",
			validateFunc: func() {
				c := connectJetStream(s.T())
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				sub, err := c.Subscribe(ctx, "x.live", func(context.Context, *nats.Msg) {})
				s.Require().NoError(err)

				s.Never(
					func() bool { return !sub.IsValid() },
					100*time.Millisecond,
					10*time.Millisecond,
				)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *MessagingPublicTestSuite) TestQueueSubscribe() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "on a server each message reaches one member of the queue",
			validateFunc: func() {
				srv := startServer(s.T(), &server.Options{Host: "127.0.0.1", Port: -1})
				members := make([]*client.Client, 2)
				for i := range members {
					members[i] = client.New(slog.New(slog.DiscardHandler), &client.Options{
						URLs: []string{srv.ClientURL()},
					})
					s.Require().NoError(members[i].Connect(s.ctx))
					s.T().Cleanup(members[i].Close)
				}
				before := srv.NumSubscriptions()

				var mu sync.Mutex
				got := map[string]int{}
				for _, c := range members {
					_, err := c.QueueSubscribe(s.ctx, "enroll.request", "controllers",
						func(_ context.Context, msg *nats.Msg) {
							mu.Lock()
							defer mu.Unlock()
							got[string(msg.Data)]++
						})
					s.Require().NoError(err)
				}
				// The server has the two members before the first message.
				s.Eventually(func() bool {
					return srv.NumSubscriptions() == before+2
				}, time.Second, time.Millisecond)

				const sent = 20
				for i := range sent {
					s.Require().NoError(
						members[0].PublishCore(s.ctx, "enroll.request", fmt.Appendf(nil, "%d", i)),
					)
				}
				total := func() int {
					mu.Lock()
					defer mu.Unlock()
					n := 0
					for _, count := range got {
						n += count
					}

					return n
				}
				s.Eventually(func() bool { return total() == sent }, time.Second, time.Millisecond)
				s.Never(
					func() bool { return total() > sent },
					100*time.Millisecond,
					time.Millisecond,
				)
				mu.Lock()
				defer mu.Unlock()
				s.Len(got, sent)
			},
		},
		{
			name: "the end of ctx unsubscribes",
			validateFunc: func() {
				logs := &syncBuffer{}
				c := s.realClient(logs)
				ctx, cancel := context.WithCancel(s.ctx)

				sub, err := c.QueueSubscribe(ctx, "x", "q", func(context.Context, *nats.Msg) {})
				s.Require().NoError(err)
				s.True(sub.IsValid())
				cancel()

				s.Eventually(func() bool { return !sub.IsValid() }, time.Second, time.Millisecond)
				s.Contains(logs.String(), "unsubscribing at the end of ctx")
			},
		},
		{
			name: "a closed client refuses",
			validateFunc: func() {
				c := s.realClient(io.Discard)
				c.Close()

				_, err := c.QueueSubscribe(s.ctx, "x", "q", func(context.Context, *nats.Msg) {})
				s.ErrorIs(err, client.ErrNotConnected)
			},
		},
		{
			name: "each message runs its handler in a consumer span that continues its trace",
			validateFunc: func() {
				previous := otel.GetTextMapPropagator()
				otel.SetTextMapPropagator(propagation.TraceContext{})
				defer otel.SetTextMapPropagator(previous)
				spans := tracetest.NewSpanRecorder()
				reader := sdkmetric.NewManualReader()
				c := client.New(slog.Default(), &client.Options{
					Telemetry:      true,
					TracerProvider: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
					MeterProvider:  sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
				})
				client.SetJetStream(c, s.js)
				c.NC = s.nc

				var deliver nats.MsgHandler
				s.nc.EXPECT().
					QueueSubscribe("enroll.request", "controllers", gomock.Any()).
					DoAndReturn(func(_, _ string, h nats.MsgHandler) (*nats.Subscription, error) {
						deliver = h
						return &nats.Subscription{}, nil
					})
				var handled trace.SpanContext
				_, err := c.QueueSubscribe(s.ctx, "enroll.request", "controllers",
					func(ctx context.Context, _ *nats.Msg) {
						handled = trace.SpanContextFromContext(ctx)
					})
				s.Require().NoError(err)
				deliver(&nats.Msg{
					Subject: "enroll.request",
					Header:  nats.Header{"traceparent": {w3cTraceparent}},
				})

				ended := spans.Ended()
				s.Require().Len(ended, 1)
				s.Equal("nats.receive", ended[0].Name())
				s.Equal(trace.SpanKindConsumer, ended[0].SpanKind())
				s.Equal(
					"4bf92f3577b34da6a3ce929d0e0e4736",
					ended[0].SpanContext().TraceID().String(),
				)
				s.Equal("00f067aa0ba902b7", ended[0].Parent().SpanID().String())
				s.Equal(ended[0].SpanContext().SpanID(), handled.SpanID())

				var rm metricdata.ResourceMetrics
				s.Require().NoError(reader.Collect(s.ctx, &rm))
				s.Require().Len(rm.ScopeMetrics, 1)
				points := rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.Histogram[float64]).DataPoints
				s.Require().Len(points, 1)
				op, _ := points[0].Attributes.Value("db.operation.name")
				s.Equal("nats.receive", op.AsString())
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *MessagingPublicTestSuite) TestRefusal() {
	// refusing gives a client of a server whose user may subscribe to the
	// subjects of allowed only.
	refusing := func(allowed ...string) *client.Client {
		srv := startServer(s.T(), &server.Options{
			Host: "127.0.0.1", Port: -1,
			Users: []*server.User{{
				Username: "agent", Password: "pass",
				Permissions: &server.Permissions{
					Publish:   &server.SubjectPermission{Allow: []string{"_INBOX.>"}},
					Subscribe: &server.SubjectPermission{Allow: allowed},
				},
			}},
		})
		c := client.New(slog.New(slog.DiscardHandler), &client.Options{
			URLs: []string{srv.ClientURL()},
			Auth: client.AuthOptions{
				AuthType: client.UserPassAuth, Username: "agent", Password: "pass",
			},
		})
		s.Require().NoError(c.Connect(s.ctx))
		s.T().Cleanup(c.Close)

		return c
	}
	handler := func(context.Context, *nats.Msg) {}

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "a subject that the server refuses gives the refusal",
			validateFunc: func() {
				c := refusing("enroll.>")
				sub, err := c.Subscribe(s.ctx, "jobs.rotate", handler)
				s.Require().NoError(err)

				s.Eventually(func() bool { return c.Refusal("jobs.rotate") != nil },
					5*time.Second, time.Millisecond)
				s.Require().ErrorIs(c.Refusal("jobs.rotate"), nats.ErrPermissionViolation)
				s.ErrorContains(c.Refusal("jobs.rotate"), "jobs.rotate")
				s.True(sub.IsValid())
				s.NoError(c.Refusal("enroll.request"))
			},
		},
		{
			name: "a subject of a queue group gives the refusal too",
			validateFunc: func() {
				c := refusing("enroll.>")
				_, err := c.QueueSubscribe(s.ctx, "jobs.rotate", "controllers", handler)
				s.Require().NoError(err)

				s.Eventually(func() bool { return c.Refusal("jobs.rotate") != nil },
					5*time.Second, time.Millisecond)
			},
		},
		{
			name: "a subject that the server permits has no refusal",
			validateFunc: func() {
				c := refusing("enroll.>")
				_, err := c.Subscribe(s.ctx, "enroll.request", handler)
				s.Require().NoError(err)
				// The refusal of the second subject arrives after each answer to
				// the first.
				_, err = c.Subscribe(s.ctx, "jobs.rotate", handler)
				s.Require().NoError(err)

				s.Eventually(func() bool { return c.Refusal("jobs.rotate") != nil },
					5*time.Second, time.Millisecond)
				s.NoError(c.Refusal("enroll.request"))
			},
		},
		{
			name: "the next subscribe forgets the refusal",
			validateFunc: func() {
				var refuse nats.ErrHandler
				s.nc.EXPECT().Connect(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ string, opts ...nats.Option) (*nats.Conn, error) {
						var o nats.Options
						for _, opt := range opts {
							s.Require().NoError(opt(&o))
						}
						refuse = o.AsyncErrorCB

						return &nats.Conn{}, nil
					})
				s.nc.EXPECT().Subscribe("jobs.rotate", gomock.Any()).
					Return(&nats.Subscription{}, nil)
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{"nats://192.0.2.1:4222"},
				})
				c.NC = s.nc
				s.Require().NoError(c.Connect(s.ctx))
				refuse(nil, nil, fmt.Errorf("%w: Permissions Violation for Subscription to %q",
					nats.ErrPermissionViolation, "jobs.rotate"))
				s.Require().Error(c.Refusal("jobs.rotate"))

				_, err := c.Subscribe(s.ctx, "jobs.rotate", handler)
				s.Require().NoError(err)
				s.NoError(c.Refusal("jobs.rotate"))
				// The refusal of a publish is not one of a subscription.
				refuse(nil, nil, fmt.Errorf("%w: Permissions Violation for Publish to %q",
					nats.ErrPermissionViolation, "jobs.rotate"))
				s.NoError(c.Refusal("jobs.rotate"))
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

// realClient is a client that is connected to a NATS server that runs for
// the test.
func (s *MessagingPublicTestSuite) realClient(
	logs io.Writer,
) *client.Client {
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1})
	s.Require().NoError(err)
	srv.Start()
	s.Require().True(srv.ReadyForConnections(5 * time.Second))
	s.T().Cleanup(srv.Shutdown)

	c := client.New(
		slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		&client.Options{
			URLs: []string{srv.ClientURL()},
		},
	)
	s.Require().NoError(c.Connect(context.Background()))
	s.T().Cleanup(c.Close)

	return c
}

// msg returns a message on subject that expects one reply: an Ack, a Nak, a
// Term or an InProgress, as reply names, which returns replyErr. The mock fails
// the test on each other reply.
func (s *MessagingPublicTestSuite) msg(
	subject string,
	reply string,
	replyErr error,
) *mocks.MockMsg {
	m := mocks.NewMockMsg(s.ctrl)
	m.EXPECT().Subject().Return(subject).AnyTimes()
	m.EXPECT().Headers().Return(nats.Header{}).AnyTimes()
	switch reply {
	case "ack":
		m.EXPECT().Ack().Return(replyErr)
	case "nak":
		m.EXPECT().Nak().Return(replyErr)
	case "term":
		m.EXPECT().Term().Return(replyErr)
	case "in-progress":
		m.EXPECT().InProgress().Return(replyErr)
	}

	return m
}

// batchOf returns a batch of msgs, whose Error is err.
func (s *MessagingPublicTestSuite) batchOf(
	err error,
	msgs ...jetstream.Msg,
) *mocks.MockMessageBatch {
	ch := make(chan jetstream.Msg, len(msgs))
	for _, m := range msgs {
		ch <- m
	}
	close(ch)
	batch := mocks.NewMockMessageBatch(s.ctrl)
	batch.EXPECT().Messages().Return(ch)
	batch.EXPECT().Error().Return(err)

	return batch
}

func (s *MessagingPublicTestSuite) TestConsume() {
	// jobs returns a client of a real NATS server that has the stream JOBS
	// and its durable consumer agent. The rows that use it need a real pull
	// request, which a mock cannot give.
	jobs := func() *client.Client {
		c := connectJetStream(s.T())
		ctx := context.Background()
		s.Require().NoError(c.StreamCreateOrUpdate(ctx, jetstream.StreamConfig{
			Name:     "JOBS",
			Subjects: []string{"jobs.>"},
			Storage:  jetstream.MemoryStorage,
		}))
		s.Require().NoError(c.ConsumerCreateOrUpdate(ctx, "JOBS", jetstream.ConsumerConfig{
			Durable:   "agent",
			AckPolicy: jetstream.AckExplicitPolicy,
		}))

		return c
	}

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "acknowledges, negatively acknowledges, ends or keeps pending each message by the handler",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				defer cancel()

				batch := s.batchOf(nil,
					s.msg("ok", "ack", nil),
					s.msg("ack-fails", "ack", errBoom),
					s.msg("fails", "nak", nil),
					s.msg("nak-fails", "nak", errBoom),
					s.msg("terminate", "term", nil),
					s.msg("panics", "nak", nil),
					s.msg("running", "in-progress", nil),
					s.msg("in-progress-fails", "in-progress", errBoom),
				)
				consumer := mocks.NewMockConsumer(s.ctrl)
				gomock.InOrder(
					consumer.EXPECT().Fetch(8, gomock.Any()).Return(nil, nats.ErrTimeout),
					consumer.EXPECT().Fetch(8, gomock.Any()).Return(nil, errBoom),
					consumer.EXPECT().
						Fetch(8, gomock.Any()).
						DoAndReturn(func(int, ...jetstream.FetchOpt) (jetstream.MessageBatch, error) {
							// The loop stops after this batch.
							cancel()
							return batch, nil
						}),
				)
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)
				logs := &syncBuffer{}
				c := client.New(slog.New(slog.NewTextHandler(logs, nil)), &client.Options{})
				client.SetJetStream(c, s.js)

				var mu sync.Mutex
				var handled []string
				err := c.Consume(
					ctx,
					"S",
					"c",
					func(_ context.Context, m jetstream.Msg) error {
						mu.Lock()
						handled = append(handled, m.Subject())
						mu.Unlock()
						switch m.Subject() {
						case "fails", "nak-fails":
							return errBoom
						case "terminate":
							return fmt.Errorf("bad job: %w", client.ErrTerminate)
						case "running", "in-progress-fails":
							return fmt.Errorf("job runs: %w", client.ErrInProgress)
						case "panics":
							panic("handler bug")
						}

						return nil
					},
					&client.ConsumeOptions{MaxInFlight: 8},
				)

				s.ErrorIs(err, context.Canceled)
				// Consume returns only after each handler returned.
				s.ElementsMatch(
					[]string{
						"ok", "ack-fails", "fails", "nak-fails", "terminate", "panics",
						"running", "in-progress-fails",
					},
					handled,
				)
				// A keep-alive is not an error of the handler.
				s.Contains(logs.String(), "error processing message")
				s.NotContains(logs.String(), "subject=running")
				s.NotContains(logs.String(), "subject=in-progress-fails")
				s.Contains(logs.String(), "error marking in progress message")
			},
		},
		{
			name: "with shared slots fetches one message at a time, also with free places",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				defer cancel()

				consumer := mocks.NewMockConsumer(s.ctrl)
				consumer.EXPECT().
					Fetch(1, gomock.Any()).
					DoAndReturn(func(int, ...jetstream.FetchOpt) (jetstream.MessageBatch, error) {
						cancel()
						return nil, nats.ErrTimeout
					})
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

				err := s.client.Consume(ctx, "S", "c",
					func(context.Context, jetstream.Msg) error { return nil },
					&client.ConsumeOptions{MaxInFlight: 6, Slots: client.NewSlots(4)},
				)

				s.ErrorIs(err, context.Canceled)
			},
		},
		{
			name: "when ctx ends while each slot is in use returns at once",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				defer cancel()

				consumer := mocks.NewMockConsumer(s.ctrl)
				consumer.EXPECT().
					Fetch(1, gomock.Any()).
					Return(s.batchOf(nil, s.msg("jobs.a", "ack", nil)), nil).
					Times(1)
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

				started := make(chan struct{})
				done := make(chan error, 1)
				go func() {
					// The handler holds the one slot until ctx ends, so Consume
					// waits in the select for a free slot or the end of ctx, and
					// the end of ctx comes first.
					done <- s.client.Consume(ctx, "S", "c", func(ctx context.Context, _ jetstream.Msg) error {
						close(started)
						<-ctx.Done()

						return nil
					}, &client.ConsumeOptions{MaxInFlight: 1})
				}()

				<-started
				cancel()

				s.ErrorIs(<-done, context.Canceled)
			},
		},
		{
			name: "waits longer after each failed fetch",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				defer cancel()

				consumer := mocks.NewMockConsumer(s.ctrl)
				var times []time.Time
				consumer.EXPECT().
					Fetch(gomock.Any(), gomock.Any()).
					DoAndReturn(func(int, ...jetstream.FetchOpt) (jetstream.MessageBatch, error) {
						times = append(times, time.Now())
						if len(times) == 3 {
							cancel()
						}
						return nil, errBoom
					}).
					Times(3)
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

				err := s.client.Consume(ctx, "S", "c", func(context.Context, jetstream.Msg) error {
					return nil
				}, nil)

				s.ErrorIs(err, context.Canceled)
				s.GreaterOrEqual(times[1].Sub(times[0]), 100*time.Millisecond)
				s.GreaterOrEqual(times[2].Sub(times[1]), 200*time.Millisecond)
			},
		},
		{
			name: "a failed batch is a failed fetch, and a batch that times out is not",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				defer cancel()

				consumer := mocks.NewMockConsumer(s.ctrl)
				gomock.InOrder(
					consumer.EXPECT().
						Fetch(1, gomock.Any()).
						Return(s.batchOf(nats.ErrTimeout), nil),
					consumer.EXPECT().Fetch(1, gomock.Any()).Return(s.batchOf(errBoom), nil),
					consumer.EXPECT().
						Fetch(1, gomock.Any()).
						DoAndReturn(func(int, ...jetstream.FetchOpt) (jetstream.MessageBatch, error) {
							cancel()
							return nil, context.Canceled
						}),
				)
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

				err := s.client.Consume(ctx, "S", "c", func(context.Context, jetstream.Msg) error {
					return nil
				}, &client.ConsumeOptions{MaxInFlight: 1})
				s.ErrorIs(err, context.Canceled)
			},
		},
		{
			name: "when ctx ends in the wait after a failed fetch returns at once",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				defer cancel()

				consumer := mocks.NewMockConsumer(s.ctrl)
				consumer.EXPECT().
					Fetch(gomock.Any(), gomock.Any()).
					DoAndReturn(func(int, ...jetstream.FetchOpt) (jetstream.MessageBatch, error) {
						time.AfterFunc(20*time.Millisecond, cancel)
						return nil, errBoom
					})
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

				err := s.client.Consume(ctx, "S", "c", func(context.Context, jetstream.Msg) error {
					return nil
				}, nil)
				s.ErrorIs(err, context.Canceled)
			},
		},
		{
			name: "a failure that a retry cannot fix ends Consume",
			validateFunc: func() {
				for _, fetchErr := range []error{
					nats.ErrConnectionClosed,
					jetstream.ErrConsumerNotFound,
					jetstream.ErrConsumerDeleted,
					jetstream.ErrStreamNotFound,
					jetstream.ErrNoStreamResponse,
				} {
					consumer := mocks.NewMockConsumer(s.ctrl)
					consumer.EXPECT().Fetch(gomock.Any(), gomock.Any()).Return(nil, fetchErr)
					s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

					err := s.client.Consume(
						s.ctx,
						"S",
						"c",
						func(context.Context, jetstream.Msg) error {
							return nil
						},
						nil,
					)
					s.ErrorIs(err, fetchErr)
					s.ErrorContains(err, "failed to fetch from consumer c")
				}
			},
		},
		{
			name: "when ctx ends while each handler runs returns after they return",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				defer cancel()

				consumer := mocks.NewMockConsumer(s.ctrl)
				consumer.EXPECT().
					Fetch(1, gomock.Any()).
					Return(s.batchOf(nil, s.msg("slow", "ack", nil)), nil)
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

				started := make(chan struct{})
				go func() {
					<-started
					cancel()
				}()

				// The handler runs until ctx ends. Consume returns only after
				// it returns.
				returned := false
				err := s.client.Consume(
					ctx,
					"S",
					"c",
					func(ctx context.Context, _ jetstream.Msg) error {
						close(started)
						<-ctx.Done()
						returned = true

						return nil
					},
					&client.ConsumeOptions{MaxInFlight: 1},
				)
				s.ErrorIs(err, context.Canceled)
				s.True(returned)
			},
		},
		{
			name: "with no options uses the defaults",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				cancel()
				s.js.EXPECT().
					Consumer(gomock.Any(), "S", "c").
					Return(mocks.NewMockConsumer(s.ctrl), nil)

				err := s.client.Consume(ctx, "S", "c", func(context.Context, jetstream.Msg) error {
					return nil
				}, nil)
				s.ErrorIs(err, context.Canceled)
			},
		},
		{
			name: "when the consumer is not there returns the error",
			validateFunc: func() {
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(nil, errBoom)

				err := s.client.Consume(
					s.ctx,
					"S",
					"c",
					func(context.Context, jetstream.Msg) error {
						return nil
					},
					nil,
				)
				s.EqualError(err, "failed to get consumer c from stream S: boom")
			},
		},
		{
			name: "asks for only the slots that are free, while a handler holds one",
			validateFunc: func() {
				ctx, cancel := context.WithCancel(s.ctx)
				defer cancel()

				// The handler of the first message holds its slot until the
				// second fetch. So the second turn of the loop takes one slot,
				// finds no other free, and asks for one message.
				release := make(chan struct{})
				consumer := mocks.NewMockConsumer(s.ctrl)
				gomock.InOrder(
					consumer.EXPECT().
						Fetch(2, gomock.Any()).
						Return(s.batchOf(nil, s.msg("jobs.a", "ack", nil)), nil),
					consumer.EXPECT().
						Fetch(1, gomock.Any()).
						DoAndReturn(func(int, ...jetstream.FetchOpt) (jetstream.MessageBatch, error) {
							close(release)
							cancel()

							return nil, nats.ErrTimeout
						}),
				)
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

				err := s.client.Consume(ctx, "S", "c", func(context.Context, jetstream.Msg) error {
					<-release

					return nil
				}, &client.ConsumeOptions{MaxInFlight: 2})
				s.ErrorIs(err, context.Canceled)
			},
		},
		{
			name: "on a server gives a published message to the handler",
			validateFunc: func() {
				c := jobs()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				got := make(chan string, 1)
				done := make(chan error, 1)
				go func() {
					done <- c.Consume(ctx, "JOBS", "agent",
						func(_ context.Context, msg jetstream.Msg) error {
							got <- string(msg.Data())
							return nil
						}, nil)
				}()

				s.Require().
					NoError(c.Publish(context.Background(), "jobs.x", []byte("job-1")))
				select {
				case data := <-got:
					s.Equal("job-1", data)
				case <-time.After(5 * time.Second):
					s.Fail("the handler did not get the message")
				}
				cancel()
				s.ErrorIs(<-done, context.Canceled)
			},
		},
		{
			name: "on a server handles up to MaxInFlight messages at the same time",
			validateFunc: func() {
				c := jobs()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				var mu sync.Mutex
				running, most, handled := 0, 0, 0
				release := make(chan struct{})
				done := make(chan error, 1)
				go func() {
					done <- c.Consume(ctx, "JOBS", "agent",
						func(context.Context, jetstream.Msg) error {
							mu.Lock()
							running++
							most = max(most, running)
							mu.Unlock()
							<-release
							mu.Lock()
							running--
							handled++
							mu.Unlock()
							return nil
						}, &client.ConsumeOptions{MaxInFlight: 2})
				}()

				for i := range 5 {
					s.Require().NoError(
						c.Publish(context.Background(), "jobs.x", fmt.Appendf(nil, "job-%d", i)),
					)
				}
				s.Eventually(func() bool {
					mu.Lock()
					defer mu.Unlock()
					return running == 2
				}, 5*time.Second, 10*time.Millisecond)
				close(release)
				s.Eventually(func() bool {
					mu.Lock()
					defer mu.Unlock()
					return handled == 5
				}, 5*time.Second, 10*time.Millisecond)
				cancel()
				s.ErrorIs(<-done, context.Canceled)
				s.Equal(2, most)
			},
		},
		{
			name: "on a server two Consumes that share slots handle at most the slots together",
			validateFunc: func() {
				c := jobs()
				// A second consumer of the stream, which gets each message too.
				s.Require().NoError(c.ConsumerCreateOrUpdate(
					context.Background(),
					"JOBS",
					jetstream.ConsumerConfig{
						Durable:   "any",
						AckPolicy: jetstream.AckExplicitPolicy,
					},
				))
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				var mu sync.Mutex
				running, most, handled := 0, 0, 0
				release := make(chan struct{})
				handler := func(context.Context, jetstream.Msg) error {
					mu.Lock()
					running++
					most = max(most, running)
					mu.Unlock()
					<-release
					mu.Lock()
					running--
					handled++
					mu.Unlock()
					return nil
				}
				slots := client.NewSlots(3)
				done := make(chan error, 2)
				for _, consumer := range []string{"agent", "any"} {
					go func() {
						done <- c.Consume(ctx, "JOBS", consumer, handler,
							&client.ConsumeOptions{MaxInFlight: 10, Slots: slots})
					}()
				}

				for i := range 5 {
					s.Require().NoError(
						c.Publish(context.Background(), "jobs.x", fmt.Appendf(nil, "job-%d", i)),
					)
				}
				s.Eventually(func() bool {
					mu.Lock()
					defer mu.Unlock()
					return running == 3
				}, 5*time.Second, 10*time.Millisecond)
				// No fourth handler starts while the three run.
				time.Sleep(200 * time.Millisecond)
				close(release)
				s.Eventually(func() bool {
					mu.Lock()
					defer mu.Unlock()
					return handled == 10
				}, 5*time.Second, 10*time.Millisecond)
				cancel()
				s.ErrorIs(<-done, context.Canceled)
				s.ErrorIs(<-done, context.Canceled)
				s.Equal(3, most)
			},
		},
		{
			name: "on a server a Consume with no message gives a shared place to the next in turn",
			validateFunc: func() {
				defer client.SetSharedFetchWait(200 * time.Millisecond)()
				c := jobs()
				for name, filter := range map[string]string{"idle": "jobs.none", "busy": "jobs.x"} {
					s.Require().NoError(c.ConsumerCreateOrUpdate(context.Background(), "JOBS",
						jetstream.ConsumerConfig{
							Durable: name, FilterSubject: filter,
							AckPolicy: jetstream.AckExplicitPolicy,
						}))
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				slots := client.NewSlots(1)
				got := make(chan string, 1)
				done := make(chan error, 2)
				// The idle consumer takes the one place first, and waits in
				// its fetch.
				go func() {
					done <- c.Consume(ctx, "JOBS", "idle",
						func(context.Context, jetstream.Msg) error { return nil },
						&client.ConsumeOptions{Slots: slots})
				}()
				js, err := c.JetStream()
				s.Require().NoError(err)
				s.Eventually(func() bool {
					cons, err := js.Consumer(context.Background(), "JOBS", "idle")
					if err != nil {
						return false
					}
					info, err := cons.Info(context.Background())

					return err == nil && info.NumWaiting > 0
				}, 5*time.Second, 10*time.Millisecond)
				go func() {
					done <- c.Consume(ctx, "JOBS", "busy",
						func(_ context.Context, m jetstream.Msg) error {
							got <- string(m.Data())
							return nil
						}, &client.ConsumeOptions{Slots: slots})
				}()

				s.Require().
					NoError(c.Publish(context.Background(), "jobs.x", []byte("job-1")))
				select {
				case data := <-got:
					s.Equal("job-1", data)
				case <-time.After(3 * time.Second):
					s.Fail("the busy consumer did not get the place")
				}
				cancel()
				s.ErrorIs(<-done, context.Canceled)
				s.ErrorIs(<-done, context.Canceled)
			},
		},
		{
			name: "on a server when ctx ends while it waits for a message returns at once",
			validateFunc: func() {
				c := jobs()
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() {
					done <- c.Consume(ctx, "JOBS", "agent",
						func(context.Context, jetstream.Msg) error { return nil }, nil)
				}()

				// Wait until the server has the pull request of Consume. It
				// expires after 30 seconds, so a return within 2 seconds shows
				// that ctx ended it.
				js, err := c.JetStream()
				s.Require().NoError(err)
				s.Eventually(func() bool {
					cons, err := js.Consumer(context.Background(), "JOBS", "agent")
					if err != nil {
						return false
					}
					info, err := cons.Info(context.Background())

					return err == nil && info.NumWaiting > 0
				}, 5*time.Second, 10*time.Millisecond)
				began := time.Now()
				cancel()

				select {
				case err := <-done:
					s.ErrorIs(err, context.Canceled)
					s.Less(time.Since(began), 2*time.Second)
				case <-time.After(5 * time.Second):
					s.Fail("Consume did not return when ctx ended")
				}
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func TestMessagingPublicTestSuite(t *testing.T) {
	suite.Run(t, new(MessagingPublicTestSuite))
}
