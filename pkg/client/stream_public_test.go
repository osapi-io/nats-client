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
	"log/slog"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/suite"
	"go.uber.org/mock/gomock"

	"github.com/osapi-io/nats-client/pkg/client"
	"github.com/osapi-io/nats-client/pkg/client/mocks"
)

type StreamPublicTestSuite struct {
	suite.Suite

	ctrl   *gomock.Controller
	js     *mocks.MockJetStream
	stream *mocks.MockStream
	client *client.Client
	ctx    context.Context
}

func (s *StreamPublicTestSuite) SetupTest() {
	s.ctrl = gomock.NewController(s.T())
	s.js = mocks.NewMockJetStream(s.ctrl)
	s.stream = mocks.NewMockStream(s.ctrl)
	s.client = client.New(slog.Default(), &client.Options{})
	client.SetJetStream(s.client, s.js)
	s.ctx = context.Background()
}

func (s *StreamPublicTestSuite) SetupSubTest() {
	s.SetupTest()
}

// open makes the server return the handle of the stream "S" once.
func (s *StreamPublicTestSuite) open() {
	s.js.EXPECT().Stream(gomock.Any(), "S").Return(s.stream, nil)
}

func (s *StreamPublicTestSuite) TestStreamCreateOrUpdate() {
	cfg := jetstream.StreamConfig{Name: "S", Subjects: []string{"jobs.>"}}

	tests := []struct {
		name     string
		setup    func()
		wantErr  string
		wantKept bool
		// server, when set, runs the call against a real NATS server,
		// because only a server shows which storage type it keeps.
		server       *jetstream.StreamConfig
		validateFunc func(jetstream.StreamConfig)
	}{
		{
			name: "when the stream is made keeps its handle",
			setup: func() {
				s.js.EXPECT().CreateOrUpdateStream(gomock.Any(), cfg).Return(s.stream, nil)
			},
			wantKept: true,
		},
		{
			name: "when the storage type differs keeps it and applies the rest",
			setup: func() {
				kept := cfg
				kept.Storage = jetstream.MemoryStorage
				s.js.EXPECT().CreateOrUpdateStream(gomock.Any(), cfg).Return(nil, errStorageType)
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(s.stream, nil)
				s.stream.EXPECT().CachedInfo().Return(&jetstream.StreamInfo{
					Config: jetstream.StreamConfig{Name: "S", Storage: jetstream.MemoryStorage},
				})
				s.js.EXPECT().UpdateStream(gomock.Any(), kept).Return(s.stream, nil)
			},
			wantKept: true,
		},
		{
			name: "when the storage type differs and the stream cannot be read returns the error",
			setup: func() {
				s.js.EXPECT().CreateOrUpdateStream(gomock.Any(), cfg).Return(nil, errStorageType)
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(nil, errBoom)
			},
			wantErr: "error creating/updating stream S: boom",
		},
		{
			name: "when the storage type differs and the update fails returns the error",
			setup: func() {
				s.js.EXPECT().CreateOrUpdateStream(gomock.Any(), cfg).Return(nil, errStorageType)
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(s.stream, nil)
				s.stream.EXPECT().CachedInfo().Return(&jetstream.StreamInfo{})
				s.js.EXPECT().UpdateStream(gomock.Any(), cfg).Return(nil, errBoom)
			},
			wantErr: "error creating/updating stream S: boom",
		},
		{
			name: "when the server refuses returns the error",
			setup: func() {
				s.js.EXPECT().CreateOrUpdateStream(gomock.Any(), cfg).Return(nil, errBoom)
			},
			wantErr: "error creating/updating stream S: boom",
		},
		{
			name: "on a server a new storage type keeps the old one, and applies the rest",
			server: &jetstream.StreamConfig{
				Name:     "AUDIT",
				Subjects: []string{"audit.>", "more.>"},
				Storage:  jetstream.FileStorage,
			},
			validateFunc: func(got jetstream.StreamConfig) {
				s.Equal(jetstream.MemoryStorage, got.Storage)
				s.Equal([]string{"audit.>", "more.>"}, got.Subjects)
			},
		},
		{
			name: "on a server the same storage type applies the change",
			server: &jetstream.StreamConfig{
				Name:     "AUDIT",
				Subjects: []string{"audit.>", "other.>"},
				Storage:  jetstream.MemoryStorage,
			},
			validateFunc: func(got jetstream.StreamConfig) {
				s.Equal(jetstream.MemoryStorage, got.Storage)
				s.Equal([]string{"audit.>", "other.>"}, got.Subjects)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			if tc.server != nil {
				c := connectJetStream(s.T())
				s.Require().NoError(c.StreamCreateOrUpdate(s.ctx, jetstream.StreamConfig{
					Name:     "AUDIT",
					Subjects: []string{"audit.>"},
					Storage:  jetstream.MemoryStorage,
				}))
				s.Require().NoError(c.StreamCreateOrUpdate(s.ctx, *tc.server))

				info, err := c.StreamInfo(s.ctx, "AUDIT")
				s.Require().NoError(err)
				tc.validateFunc(info.Config)

				return
			}
			tc.setup()

			err := s.client.StreamCreateOrUpdate(s.ctx, cfg)
			if tc.wantErr != "" {
				s.EqualError(err, tc.wantErr)
				return
			}
			s.Require().NoError(err)

			if !tc.wantKept {
				s.open()
			}
			s.stream.EXPECT().Info(gomock.Any()).Return(&jetstream.StreamInfo{}, nil)
			_, err = s.client.StreamInfo(s.ctx, "S")
			s.NoError(err)
		})
	}
}

func (s *StreamPublicTestSuite) TestConsumerCreateOrUpdate() {
	cfg := jetstream.ConsumerConfig{Durable: "c"}

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "makes the consumer",
			validateFunc: func() {
				s.js.EXPECT().CreateOrUpdateConsumer(gomock.Any(), "S", cfg).Return(nil, nil)

				s.NoError(s.client.ConsumerCreateOrUpdate(s.ctx, "S", cfg))
			},
		},
		{
			name: "when the server refuses returns the error",
			validateFunc: func() {
				s.js.EXPECT().CreateOrUpdateConsumer(gomock.Any(), "S", cfg).Return(nil, errBoom)

				s.EqualError(
					s.client.ConsumerCreateOrUpdate(s.ctx, "S", cfg),
					"error creating consumer for stream S: boom",
				)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *StreamPublicTestSuite) TestConsumerInfo() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the info of the consumer",
			validateFunc: func() {
				info := &jetstream.ConsumerInfo{
					Name:   "c",
					Config: jetstream.ConsumerConfig{DeliverPolicy: jetstream.DeliverNewPolicy},
				}
				consumer := mocks.NewMockConsumer(s.ctrl)
				consumer.EXPECT().CachedInfo().Return(info)
				s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(consumer, nil)

				got, err := s.client.ConsumerInfo(s.ctx, "S", "c")
				s.NoError(err)
				s.Equal(info, got)
			},
		},
		{
			name: "when the consumer is not there returns ErrConsumerNotFound",
			validateFunc: func() {
				s.js.EXPECT().
					Consumer(gomock.Any(), "S", "c").
					Return(nil, jetstream.ErrConsumerNotFound)

				_, err := s.client.ConsumerInfo(s.ctx, "S", "c")
				s.ErrorIs(err, jetstream.ErrConsumerNotFound)
				s.ErrorContains(err, "failed to get consumer c of stream S")
			},
		},
		{
			name: "when the client is not connected returns ErrNotConnected",
			validateFunc: func() {
				client.SetJetStream(s.client, nil)

				_, err := s.client.ConsumerInfo(s.ctx, "S", "c")
				s.ErrorIs(err, client.ErrNotConnected)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *StreamPublicTestSuite) TestConsumerDelete() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "deletes the consumer",
			validateFunc: func() {
				s.js.EXPECT().DeleteConsumer(gomock.Any(), "S", "c").Return(nil)

				s.NoError(s.client.ConsumerDelete(s.ctx, "S", "c"))
			},
		},
		{
			name: "when the consumer is not there returns ErrConsumerNotFound",
			validateFunc: func() {
				s.js.EXPECT().
					DeleteConsumer(gomock.Any(), "S", "c").
					Return(jetstream.ErrConsumerNotFound)

				err := s.client.ConsumerDelete(s.ctx, "S", "c")
				s.ErrorIs(err, jetstream.ErrConsumerNotFound)
				s.ErrorContains(err, "failed to delete consumer c of stream S")
			},
		},
		{
			name: "when the client is not connected returns ErrNotConnected",
			validateFunc: func() {
				client.SetJetStream(s.client, nil)

				s.ErrorIs(s.client.ConsumerDelete(s.ctx, "S", "c"), client.ErrNotConnected)
			},
		},
		{
			name: "on a server, a deleted consumer can be made again with a new deliver policy",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.Require().NoError(c.StreamCreateOrUpdate(s.ctx, jetstream.StreamConfig{
					Name:     "JOBS",
					Subjects: []string{"jobs.>"},
					Storage:  jetstream.MemoryStorage,
				}))
				s.Require().NoError(c.ConsumerCreateOrUpdate(
					s.ctx,
					"JOBS",
					jetstream.ConsumerConfig{
						Durable:       "agent",
						DeliverPolicy: jetstream.DeliverAllPolicy,
					},
				))
				next := jetstream.ConsumerConfig{
					Durable:       "agent",
					DeliverPolicy: jetstream.DeliverNewPolicy,
				}
				s.Require().Error(c.ConsumerCreateOrUpdate(s.ctx, "JOBS", next))

				s.Require().NoError(c.ConsumerDelete(s.ctx, "JOBS", "agent"))
				_, err := c.ConsumerInfo(s.ctx, "JOBS", "agent")
				s.ErrorIs(err, jetstream.ErrConsumerNotFound)
				s.ErrorIs(c.ConsumerDelete(s.ctx, "JOBS", "agent"), jetstream.ErrConsumerNotFound)

				s.Require().NoError(c.ConsumerCreateOrUpdate(s.ctx, "JOBS", next))
				info, err := c.ConsumerInfo(s.ctx, "JOBS", "agent")
				s.Require().NoError(err)
				s.Equal(jetstream.DeliverNewPolicy, info.Config.DeliverPolicy)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

// jobs makes the stream "JOBS" on the server of c, with a message for each of
// data, and the durable consumer of cfg on it.
func (s *StreamPublicTestSuite) jobs(
	c *client.Client,
	cfg jetstream.ConsumerConfig,
	data ...string,
) {
	s.Require().NoError(c.StreamCreateOrUpdate(s.ctx, jetstream.StreamConfig{
		Name:     "JOBS",
		Subjects: []string{"jobs.>"},
		Storage:  jetstream.MemoryStorage,
	}))
	for _, d := range data {
		s.Require().NoError(c.Publish(s.ctx, "jobs.x", []byte(d)))
	}
	if cfg.Durable != "" {
		s.Require().NoError(c.ConsumerCreateOrUpdate(s.ctx, "JOBS", cfg))
	}
}

func (s *StreamPublicTestSuite) TestConsumerNames() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "on a server returns the name of each consumer",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, jetstream.ConsumerConfig{Durable: "a"})
				s.Require().NoError(c.ConsumerCreateOrUpdate(
					s.ctx, "JOBS", jetstream.ConsumerConfig{Durable: "b"}))

				names, err := c.ConsumerNames(s.ctx, "JOBS")
				s.NoError(err)
				s.ElementsMatch([]string{"a", "b"}, names)
			},
		},
		{
			name: "on a server a stream with no consumer returns no name",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, jetstream.ConsumerConfig{})

				names, err := c.ConsumerNames(s.ctx, "JOBS")
				s.NoError(err)
				s.Empty(names)
			},
		},
		{
			name: "on a server when the stream is gone returns the error, and asks again",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, jetstream.ConsumerConfig{Durable: "a"})
				_, err := c.ConsumerNames(s.ctx, "JOBS")
				s.Require().NoError(err)
				js, err := c.JetStream()
				s.Require().NoError(err)
				s.Require().NoError(js.DeleteStream(s.ctx, "JOBS"))

				_, err = c.ConsumerNames(s.ctx, "JOBS")
				s.ErrorContains(err, "failed to list the consumers of stream JOBS")

				s.jobs(c, jetstream.ConsumerConfig{Durable: "b"})
				names, err := c.ConsumerNames(s.ctx, "JOBS")
				s.NoError(err)
				s.Equal([]string{"b"}, names)
			},
		},
		{
			name: "when the stream is not there returns the error",
			validateFunc: func() {
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(nil, errBoom)

				_, err := s.client.ConsumerNames(s.ctx, "S")
				s.EqualError(err, "failed to get stream S: boom")
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *StreamPublicTestSuite) TestConsumerFetch() {
	first := mocks.NewMockMsg(gomock.NewController(s.T()))
	pinned := jetstream.ConsumerConfig{
		Durable:        "sink",
		AckPolicy:      jetstream.AckAllPolicy,
		PriorityPolicy: jetstream.PriorityPolicyPinned,
		PriorityGroups: []string{"g"},
		PinnedTTL:      time.Minute,
	}
	// consumer makes the server return a handle of the consumer "c" of the
	// stream "S" once.
	consumer := func() *mocks.MockConsumer {
		c := mocks.NewMockConsumer(s.ctrl)
		s.js.EXPECT().Consumer(gomock.Any(), "S", "c").Return(c, nil)

		return c
	}
	fetch := func(c *client.Client) ([]jetstream.Msg, error) {
		return c.ConsumerFetch(s.ctx, "S", "c", 2, time.Second, "")
	}

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the messages, and asks for the handle once",
			validateFunc: func() {
				c := consumer()
				c.EXPECT().Fetch(2, gomock.Any()).Return(s.batch(nil, first), nil)
				c.EXPECT().Fetch(2, gomock.Any()).Return(s.batch(nil), nil)

				msgs, err := fetch(s.client)
				s.NoError(err)
				s.Equal([]jetstream.Msg{first}, msgs)
				msgs, err = fetch(s.client)
				s.NoError(err)
				s.Empty(msgs)
			},
		},
		{
			name: "when the pull fails returns the error, and keeps the handle",
			validateFunc: func() {
				c := consumer()
				c.EXPECT().Fetch(2, gomock.Any()).Return(nil, errBoom)
				c.EXPECT().Fetch(2, gomock.Any()).Return(s.batch(nil, first), nil)

				_, err := fetch(s.client)
				s.EqualError(err, "failed to fetch from consumer c of stream S: boom")
				msgs, err := fetch(s.client)
				s.NoError(err)
				s.Equal([]jetstream.Msg{first}, msgs)
			},
		},
		{
			name: "when the consumer is deleted returns the messages and the error, and asks again",
			validateFunc: func() {
				consumer().EXPECT().
					Fetch(2, gomock.Any()).
					Return(s.batch(jetstream.ErrConsumerDeleted, first), nil)
				consumer().EXPECT().Fetch(2, gomock.Any()).Return(s.batch(nil), nil)

				msgs, err := fetch(s.client)
				s.ErrorIs(err, jetstream.ErrConsumerDeleted)
				s.Equal([]jetstream.Msg{first}, msgs)
				_, err = fetch(s.client)
				s.NoError(err)
			},
		},
		{
			name: "when the consumer is not there returns ErrConsumerNotFound",
			validateFunc: func() {
				s.js.EXPECT().
					Consumer(gomock.Any(), "S", "c").
					Return(nil, jetstream.ErrConsumerNotFound)

				_, err := fetch(s.client)
				s.ErrorIs(err, jetstream.ErrConsumerNotFound)
				s.ErrorContains(err, "failed to get consumer c of stream S")
			},
		},
		{
			name: "when the client is not connected returns ErrNotConnected",
			validateFunc: func() {
				client.SetJetStream(s.client, nil)

				_, err := fetch(s.client)
				s.ErrorIs(err, client.ErrNotConnected)
			},
		},
		{
			name: "with a count of 0 returns an error",
			validateFunc: func() {
				_, err := s.client.ConsumerFetch(s.ctx, "S", "c", 0, time.Second, "")
				s.EqualError(err, "fetch from consumer c: count 0 is less than 1")
			},
		},
		{
			name: "with a wait of 0 returns an error",
			validateFunc: func() {
				_, err := s.client.ConsumerFetch(s.ctx, "S", "c", 1, 0, "")
				s.EqualError(err, "fetch from consumer c: wait 0s is not more than 0")
			},
		},
		{
			name: "on a server returns the messages that came within the wait",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, jetstream.ConsumerConfig{Durable: "c"}, "job-1")

				began := time.Now()
				msgs, err := c.ConsumerFetch(s.ctx, "JOBS", "c", 3, 50*time.Millisecond, "")
				s.Require().NoError(err)
				s.Require().Len(msgs, 1)
				s.Equal("job-1", string(msgs[0].Data()))
				s.GreaterOrEqual(time.Since(began), 40*time.Millisecond)
			},
		},
		{
			name: "on a server when ctx already ended returns its error",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, jetstream.ConsumerConfig{Durable: "c"})
				ctx, cancel := context.WithCancel(s.ctx)
				cancel()

				_, err := c.ConsumerFetch(ctx, "JOBS", "c", 1, time.Second, "")
				s.ErrorIs(err, context.Canceled)
			},
		},
		{
			name: "on a server with the handle when ctx already ended sends no pull",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, jetstream.ConsumerConfig{Durable: "c"})
				_, err := c.ConsumerFetch(s.ctx, "JOBS", "c", 1, 10*time.Millisecond, "")
				s.Require().NoError(err)
				s.Require().NoError(c.Publish(s.ctx, "jobs.x", []byte("job-1")))
				ctx, cancel := context.WithCancel(s.ctx)
				cancel()

				_, err = c.ConsumerFetch(ctx, "JOBS", "c", 1, time.Second, "")
				s.ErrorIs(err, context.Canceled)
				info, err := c.ConsumerInfo(s.ctx, "JOBS", "c")
				s.Require().NoError(err)
				s.Zero(info.Delivered.Stream)
			},
		},
		{
			name: "on a server when ctx ends during the wait stops the pull at once",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, jetstream.ConsumerConfig{Durable: "c"})
				ctx, cancel := context.WithCancel(s.ctx)
				time.AfterFunc(20*time.Millisecond, cancel)

				began := time.Now()
				_, err := c.ConsumerFetch(ctx, "JOBS", "c", 1, time.Minute, "")
				s.ErrorIs(err, context.Canceled)
				s.Less(time.Since(began), time.Second)
				// The server gives a message that comes after it to no one.
				s.Require().NoError(c.Publish(s.ctx, "jobs.x", []byte("job-1")))
				time.Sleep(50 * time.Millisecond)
				info, err := c.ConsumerInfo(s.ctx, "JOBS", "c")
				s.Require().NoError(err)
				s.Zero(info.Delivered.Stream)
			},
		},
		{
			name: "on a slow link returns each message that the server delivered",
			validateFunc: func() {
				srv := startServer(s.T(), &server.Options{
					Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: s.T().TempDir(),
				})
				direct := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{srv.ClientURL()},
				})
				s.Require().NoError(direct.Connect(s.ctx))
				s.T().Cleanup(direct.Close)
				slow := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{slowProxy(s.T(), srv.Addr().String(), 10*time.Millisecond)},
				})
				s.Require().NoError(slow.Connect(s.ctx))
				s.T().Cleanup(slow.Close)
				s.jobs(direct, jetstream.ConsumerConfig{Durable: "c"})
				// Entries come during each wait, also near its end, and no
				// pull fills its count.
				done := make(chan struct{})
				published := make(chan struct{})
				go func() {
					defer close(published)
					for {
						select {
						case <-done:
							return
						case <-time.After(5 * time.Millisecond):
							s.NoError(direct.Publish(s.ctx, "jobs.x", []byte("entry")))
						}
					}
				}()

				got := 0
				for range 5 {
					msgs, err := slow.ConsumerFetch(
						s.ctx, "JOBS", "c", 100, 50*time.Millisecond, "")
					s.Require().NoError(err)
					got += len(msgs)
				}
				close(done)
				<-published

				info, err := direct.ConsumerInfo(s.ctx, "JOBS", "c")
				s.Require().NoError(err)
				s.Positive(got)
				s.Equal(info.Delivered.Stream, uint64(got))
			},
		},
		{
			name: "on a server when the consumer is deleted the next fetch says so, and a new one is read again",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, pinned, "entry-1")
				fetch := func() ([]jetstream.Msg, error) {
					return c.ConsumerFetch(s.ctx, "JOBS", "sink", 1, 50*time.Millisecond, "g")
				}
				_, err := fetch()
				s.Require().NoError(err)
				// A different client deletes it, so this client keeps the handle.
				js, err := c.JetStream()
				s.Require().NoError(err)
				s.Require().NoError(js.DeleteConsumer(s.ctx, "JOBS", "sink"))

				_, err = fetch()
				s.ErrorIs(err, nats.ErrNoResponders)
				_, err = fetch()
				s.ErrorIs(err, jetstream.ErrConsumerNotFound)
				s.Require().NoError(c.ConsumerCreateOrUpdate(s.ctx, "JOBS", pinned))
				msgs, err := fetch()
				s.NoError(err)
				s.Len(msgs, 1)
			},
		},
		{
			name: "on a server after ConsumerDelete the next fetch says that the consumer is not there",
			validateFunc: func() {
				c := connectJetStream(s.T())
				s.jobs(c, jetstream.ConsumerConfig{Durable: "c"})
				_, err := c.ConsumerFetch(s.ctx, "JOBS", "c", 1, 10*time.Millisecond, "")
				s.Require().NoError(err)
				s.Require().NoError(c.ConsumerDelete(s.ctx, "JOBS", "c"))

				_, err = c.ConsumerFetch(s.ctx, "JOBS", "c", 1, 10*time.Millisecond, "")
				s.ErrorIs(err, jetstream.ErrConsumerNotFound)
			},
		},
		{
			name: "on a server a pinned group gives the messages only to the client that pulled first",
			validateFunc: func() {
				srv := startServer(s.T(), &server.Options{
					Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: s.T().TempDir(),
				})
				connect := func() *client.Client {
					c := client.New(slog.New(slog.DiscardHandler), &client.Options{
						URLs: []string{srv.ClientURL()},
					})
					s.Require().NoError(c.Connect(s.ctx))
					s.T().Cleanup(c.Close)

					return c
				}
				a, b := connect(), connect()
				s.jobs(a, pinned, "entry-1", "entry-2")
				wait := 50 * time.Millisecond

				msgs, err := a.ConsumerFetch(s.ctx, "JOBS", "sink", 1, wait, "g")
				s.Require().NoError(err)
				s.Require().Len(msgs, 1)
				s.Require().NoError(msgs[0].Ack())
				msgs, err = b.ConsumerFetch(s.ctx, "JOBS", "sink", 1, wait, "g")
				s.Require().NoError(err)
				s.Empty(msgs)
				msgs, err = a.ConsumerFetch(s.ctx, "JOBS", "sink", 1, wait, "g")
				s.Require().NoError(err)
				s.Require().Len(msgs, 1)
				s.Equal("entry-2", string(msgs[0].Data()))
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *StreamPublicTestSuite) TestStreamInfo() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the info and asks for the handle once",
			validateFunc: func() {
				info := &jetstream.StreamInfo{State: jetstream.StreamState{Msgs: 3}}
				s.open()
				s.stream.EXPECT().Info(gomock.Any()).Return(info, nil).Times(2)

				got, err := s.client.StreamInfo(s.ctx, "S")
				s.NoError(err)
				s.Equal(info, got)
				_, err = s.client.StreamInfo(s.ctx, "S")
				s.NoError(err)
			},
		},
		{
			name: "when the stream is not there returns the error",
			validateFunc: func() {
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(nil, jetstream.ErrStreamNotFound)

				_, err := s.client.StreamInfo(s.ctx, "S")
				s.ErrorIs(err, jetstream.ErrStreamNotFound)
				s.ErrorContains(err, "failed to get stream S")
			},
		},
		{
			name: "when the info fails returns the error",
			validateFunc: func() {
				s.open()
				s.stream.EXPECT().Info(gomock.Any()).Return(nil, errBoom)

				_, err := s.client.StreamInfo(s.ctx, "S")
				s.EqualError(err, "failed to get stream info for S: boom")
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *StreamPublicTestSuite) TestStreamLastMsg() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the last message on the subject",
			validateFunc: func() {
				msg := &jetstream.RawStreamMsg{Subject: "audit.x", Sequence: 9}
				s.open()
				s.stream.EXPECT().GetLastMsgForSubject(gomock.Any(), "audit.x").Return(msg, nil)

				got, err := s.client.StreamLastMsg(s.ctx, "S", "audit.x")
				s.NoError(err)
				s.Equal(msg, got)
			},
		},
		{
			name: "when the stream is not there returns the error",
			validateFunc: func() {
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(nil, errBoom)

				_, err := s.client.StreamLastMsg(s.ctx, "S", "audit.x")
				s.ErrorIs(err, errBoom)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *StreamPublicTestSuite) TestStreamGetMsg() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the message at the sequence",
			validateFunc: func() {
				msg := &jetstream.RawStreamMsg{Subject: "jobs.x", Sequence: 7}
				s.open()
				s.stream.EXPECT().GetMsg(gomock.Any(), uint64(7)).Return(msg, nil)

				got, err := s.client.StreamGetMsg(s.ctx, "S", 7)
				s.NoError(err)
				s.Equal(msg, got)
			},
		},
		{
			name: "when the stream does not have it returns the error",
			validateFunc: func() {
				s.open()
				s.stream.EXPECT().
					GetMsg(gomock.Any(), uint64(7)).
					Return(nil, jetstream.ErrMsgNotFound)

				_, err := s.client.StreamGetMsg(s.ctx, "S", 7)
				s.ErrorIs(err, jetstream.ErrMsgNotFound)
			},
		},
		{
			name: "when the stream is not there returns the error",
			validateFunc: func() {
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(nil, errBoom)

				_, err := s.client.StreamGetMsg(s.ctx, "S", 7)
				s.ErrorIs(err, errBoom)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *StreamPublicTestSuite) TestStreamPurgeSubject() {
	tests := []struct {
		name         string
		setup        func()
		validateFunc func(error)
	}{
		{
			name: "purges the messages of the subject",
			setup: func() {
				s.open()
				s.stream.EXPECT().Purge(gomock.Any(), gomock.Any()).Return(nil)
			},
			validateFunc: func(err error) {
				s.NoError(err)
			},
		},
		{
			name: "when the purge fails returns the error with the subject",
			setup: func() {
				s.open()
				s.stream.EXPECT().Purge(gomock.Any(), gomock.Any()).Return(errBoom)
			},
			validateFunc: func(err error) {
				s.ErrorIs(err, errBoom)
				s.ErrorContains(err, "failed to purge $KV.jobs.jobs.1 from stream S")
			},
		},
		{
			name: "when the stream is not there returns the error",
			setup: func() {
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(nil, errBoom)
			},
			validateFunc: func(err error) {
				s.ErrorIs(err, errBoom)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.setup()

			tc.validateFunc(s.client.StreamPurgeSubject(s.ctx, "S", "$KV.jobs.jobs.1"))
		})
	}
}

// batch returns a batch of msgs that ends with err.
func (s *StreamPublicTestSuite) batch(
	err error,
	msgs ...jetstream.Msg,
) *mocks.MockMessageBatch {
	ch := make(chan jetstream.Msg, len(msgs))
	for _, m := range msgs {
		ch <- m
	}
	close(ch)
	b := mocks.NewMockMessageBatch(s.ctrl)
	b.EXPECT().Messages().Return(ch)
	b.EXPECT().Error().Return(err)

	return b
}

func (s *StreamPublicTestSuite) TestStreamRead() {
	first := mocks.NewMockMsg(gomock.NewController(s.T()))
	second := mocks.NewMockMsg(gomock.NewController(s.T()))
	made := &jetstream.ConsumerInfo{Stream: "S", Name: "ordered-1"}
	// ordered sets up the stream "S" to make an ordered consumer from cfg,
	// and lets the row set what the consumer does.
	ordered := func(
		cfg jetstream.OrderedConsumerConfig,
		consumer func(*mocks.MockConsumer),
	) func() {
		return func() {
			c := mocks.NewMockConsumer(s.ctrl)
			s.open()
			s.stream.EXPECT().OrderedConsumer(gomock.Any(), cfg).Return(c, nil)
			consumer(c)
		}
	}
	all := jetstream.OrderedConsumerConfig{DeliverPolicy: jetstream.DeliverAllPolicy}

	tests := []struct {
		name  string
		setup func()
		from  uint64
		count int
		// server, when set, runs the call against a real NATS server that
		// holds one message in "AUDIT", because only a real pull request
		// shows when a wait for messages ends.
		server       bool
		ctx          func() (context.Context, context.CancelFunc)
		validateFunc func(c *client.Client, msgs []jetstream.Msg, err error, took time.Duration)
	}{
		{
			name:  "from 0 reads from the first message, and deletes its consumer",
			count: 2,
			setup: ordered(all, func(c *mocks.MockConsumer) {
				c.EXPECT().FetchNoWait(2).Return(s.batch(nil, first, second), nil)
				c.EXPECT().CachedInfo().Return(made)
				s.stream.EXPECT().DeleteConsumer(gomock.Any(), "ordered-1").Return(nil)
			}),
			validateFunc: func(_ *client.Client, got []jetstream.Msg, err error, _ time.Duration) {
				s.NoError(err)
				s.Equal([]jetstream.Msg{first, second}, got)
			},
		},
		{
			name:  "from a sequence reads from that sequence",
			count: 2,
			from:  7,
			setup: ordered(jetstream.OrderedConsumerConfig{
				DeliverPolicy: jetstream.DeliverByStartSequencePolicy,
				OptStartSeq:   7,
			}, func(c *mocks.MockConsumer) {
				c.EXPECT().FetchNoWait(2).Return(s.batch(nil, first), nil)
				c.EXPECT().CachedInfo().Return(made)
				s.stream.EXPECT().DeleteConsumer(gomock.Any(), "ordered-1").Return(nil)
			}),
			validateFunc: func(_ *client.Client, got []jetstream.Msg, err error, _ time.Duration) {
				s.NoError(err)
				s.Equal([]jetstream.Msg{first}, got)
			},
		},
		{
			name:  "when the delete of its consumer fails still returns the messages",
			count: 2,
			setup: ordered(all, func(c *mocks.MockConsumer) {
				c.EXPECT().FetchNoWait(2).Return(s.batch(nil, first), nil)
				c.EXPECT().CachedInfo().Return(made)
				s.stream.EXPECT().DeleteConsumer(gomock.Any(), "ordered-1").Return(errBoom)
			}),
			validateFunc: func(_ *client.Client, got []jetstream.Msg, err error, _ time.Duration) {
				s.NoError(err)
				s.Equal([]jetstream.Msg{first}, got)
			},
		},
		{
			name:  "when the fetch fails returns the error, and deletes no consumer that was never made",
			count: 2,
			setup: ordered(all, func(c *mocks.MockConsumer) {
				c.EXPECT().FetchNoWait(2).Return(nil, errBoom)
				c.EXPECT().CachedInfo().Return(nil)
			}),
			validateFunc: func(_ *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.EqualError(err, "read stream S: boom")
			},
		},
		{
			name:  "when the batch ends with an error returns the messages and the error",
			count: 2,
			setup: ordered(all, func(c *mocks.MockConsumer) {
				c.EXPECT().FetchNoWait(2).Return(s.batch(errBoom, first), nil)
				c.EXPECT().CachedInfo().Return(&jetstream.ConsumerInfo{})
			}),
			validateFunc: func(_ *client.Client, got []jetstream.Msg, err error, _ time.Duration) {
				s.EqualError(err, "read stream S: boom")
				s.Equal([]jetstream.Msg{first}, got)
			},
		},
		{
			name:  "when the stream is not there returns the error",
			count: 2,
			setup: func() {
				s.js.EXPECT().Stream(gomock.Any(), "S").Return(nil, errBoom)
			},
			validateFunc: func(_ *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.ErrorIs(err, errBoom)
			},
		},
		{
			name:  "when the consumer cannot be made returns the error",
			count: 2,
			setup: func() {
				s.open()
				s.stream.EXPECT().OrderedConsumer(gomock.Any(), gomock.Any()).Return(nil, errBoom)
			},
			validateFunc: func(_ *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.EqualError(err, "create ordered consumer on S: boom")
			},
		},
		{
			name:  "with a count of 0 returns an error",
			count: 0,
			validateFunc: func(_ *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.EqualError(err, "read stream S: count 0 is less than 1")
			},
		},
		{
			name:  "with a count of -1 returns an error",
			count: -1,
			validateFunc: func(_ *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.EqualError(err, "read stream S: count -1 is less than 1")
			},
		},
		{
			name:  "with a count one more than MaxStreamReadCount returns an error",
			count: client.MaxStreamReadCount + 1,
			validateFunc: func(_ *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.EqualError(err, fmt.Sprintf(
					"read stream S: count %d is more than %d",
					client.MaxStreamReadCount+1,
					client.MaxStreamReadCount,
				))
			},
		},
		{
			name:  "with a huge count returns an error, and allocates nothing",
			count: 1 << 40,
			validateFunc: func(_ *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.EqualError(err, fmt.Sprintf(
					"read stream S: count %d is more than %d",
					1<<40,
					client.MaxStreamReadCount,
				))
			},
		},
		{
			name:   "on a server with fewer messages than count returns them at once",
			count:  3,
			server: true,
			validateFunc: func(_ *client.Client, msgs []jetstream.Msg, err error, took time.Duration) {
				s.Require().NoError(err)
				s.Require().Len(msgs, 1)
				s.Equal("entry-1", string(msgs[0].Data()))
				s.Less(took, time.Second)
			},
		},
		{
			name:   "on a server when ctx already ended returns its error",
			count:  3,
			server: true,
			ctx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()

				return ctx, cancel
			},
			validateFunc: func(_ *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.ErrorIs(err, context.Canceled)
			},
		},
		{
			name:   "on a server leaves no consumer behind",
			count:  3,
			server: true,
			validateFunc: func(c *client.Client, _ []jetstream.Msg, err error, _ time.Duration) {
				s.Require().NoError(err)
				for range 2 {
					_, err := c.StreamRead(context.Background(), "AUDIT", 0, 3)
					s.Require().NoError(err)
				}

				info, err := c.StreamInfo(context.Background(), "AUDIT")
				s.Require().NoError(err)
				s.Equal(0, info.State.Consumers)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			ctx, cancel := context.WithCancel(s.ctx)
			if tc.ctx != nil {
				ctx, cancel = tc.ctx()
			}
			defer cancel()

			c, stream := s.client, "S"
			if tc.server {
				c, stream = connectJetStream(s.T()), "AUDIT"
				s.Require().NoError(c.StreamCreateOrUpdate(s.ctx, jetstream.StreamConfig{
					Name:     "AUDIT",
					Subjects: []string{"audit.>"},
					Storage:  jetstream.MemoryStorage,
				}))
				s.Require().NoError(c.Publish(s.ctx, "audit.x", []byte("entry-1")))
			}
			if tc.setup != nil {
				tc.setup()
			}

			began := time.Now()
			msgs, err := c.StreamRead(ctx, stream, tc.from, tc.count)
			tc.validateFunc(c, msgs, err, time.Since(began))
		})
	}
}

func TestStreamPublicTestSuite(t *testing.T) {
	suite.Run(t, new(StreamPublicTestSuite))
}
