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
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.uber.org/mock/gomock"

	"github.com/osapi-io/nats-client/pkg/client"
	"github.com/osapi-io/nats-client/pkg/client/mocks"
)

type ConnectionPublicTestSuite struct {
	suite.Suite

	mockCtrl *gomock.Controller
	mockNATS *mocks.MockNATSConnector
	mockJS   *mocks.MockJetStream
	client   *client.Client
}

func (s *ConnectionPublicTestSuite) SetupTest() {
	s.mockCtrl = gomock.NewController(s.T())
	s.mockNATS = mocks.NewMockNATSConnector(s.mockCtrl)
	s.mockJS = mocks.NewMockJetStream(s.mockCtrl)
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	s.client = client.New(logger, &client.Options{
		URLs: []string{"nats://localhost:4222"},
	})
	s.client.NC = s.mockNATS
	client.SetJetStream(s.client, s.mockJS)
}

func (s *ConnectionPublicTestSuite) TearDownTest() {
	s.mockCtrl.Finish()
}

func (s *ConnectionPublicTestSuite) TestClose() {
	// kv is the bucket handle that the first row reads before and after Close.
	var kv *mocks.MockKeyValue
	// readers and errs are the calls that the during-calls row runs while
	// the client closes, and what each returned.
	var readers sync.WaitGroup
	var errs chan error

	tests := []struct {
		name         string
		setupFunc    func()
		validateFunc func()
	}{
		{
			name: "a call after Close is ErrNotConnected, and a new connection asks for each handle again",
			setupFunc: func() {
				ctx := context.Background()
				kv = mocks.NewMockKeyValue(s.mockCtrl)
				kv.EXPECT().Get(gomock.Any(), "k").Return(nil, jetstream.ErrKeyNotFound).Times(2)
				s.mockJS.EXPECT().KeyValue(gomock.Any(), "b").Return(kv, nil)
				_, err := s.client.KVGet(ctx, "b", "k")
				s.ErrorIs(err, jetstream.ErrKeyNotFound)

				s.mockNATS.EXPECT().Close()
			},
			validateFunc: func() {
				ctx := context.Background()
				s.Nil(client.JetStreamOf(s.client))
				_, err := s.client.KVGet(ctx, "b", "k")
				s.ErrorIs(err, client.ErrNotConnected)

				js := mocks.NewMockJetStream(s.mockCtrl)
				js.EXPECT().KeyValue(gomock.Any(), "b").Return(kv, nil)
				client.SetJetStream(s.client, js)
				_, err = s.client.KVGet(ctx, "b", "k")
				s.ErrorIs(err, jetstream.ErrKeyNotFound)
			},
		},
		{
			name: "closes the underlying connection",
			setupFunc: func() {
				s.mockNATS.EXPECT().Close()
			},
		},
		{
			name: "handles nil NC gracefully",
			setupFunc: func() {
				s.client.NC = nil
			},
		},
		{
			name: "a call that runs while the client closes returns its result or ErrNotConnected",
			setupFunc: func() {
				const goroutines, calls = 8, 200
				ctx := context.Background()
				s.mockJS.EXPECT().
					KeyValue(gomock.Any(), "b").
					Return(nil, jetstream.ErrBucketNotFound).
					AnyTimes()
				s.mockNATS.EXPECT().Close().AnyTimes()

				var started sync.WaitGroup
				errs = make(chan error, goroutines*calls)
				started.Add(goroutines)
				for range goroutines {
					readers.Go(func() {
						for i := range calls {
							_, err := s.client.KVStatus(ctx, "b")
							errs <- err
							if i == 0 {
								started.Done()
							}
						}
					})
				}
				started.Wait()
			},
			validateFunc: func() {
				readers.Wait()
				close(errs)
				for err := range errs {
					if !errors.Is(err, client.ErrNotConnected) {
						s.ErrorIs(err, jetstream.ErrBucketNotFound)
					}
				}
				_, err := s.client.KVStatus(context.Background(), "b")
				s.ErrorIs(err, client.ErrNotConnected)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.setupFunc()
			s.client.Close()
			if tc.validateFunc != nil {
				tc.validateFunc()
			}
		})
	}
}

func (s *ConnectionPublicTestSuite) TestNotConnected() {
	ctx := context.Background()
	tests := []struct {
		name         string
		call         func() error
		validateFunc func(error)
	}{
		{
			name:         "Publish",
			call:         func() error { return s.client.Publish(ctx, "x", nil) },
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name: "Consume",
			call: func() error {
				return s.client.Consume(ctx, "S", "c",
					func(context.Context, jetstream.Msg) error { return nil }, nil)
			},
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name: "KVCreateOrUpdate",
			call: func() error {
				return s.client.KVCreateOrUpdate(ctx, jetstream.KeyValueConfig{Bucket: "b"})
			},
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name:         "KVGet",
			call:         func() error { _, err := s.client.KVGet(ctx, "b", "k"); return err },
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name: "ObjectStoreCreateOrUpdate",
			call: func() error {
				return s.client.ObjectStoreCreateOrUpdate(
					ctx, jetstream.ObjectStoreConfig{Bucket: "b"})
			},
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name:         "ObjectInfo",
			call:         func() error { _, err := s.client.ObjectInfo(ctx, "b", "o"); return err },
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name:         "ObjectGetBytes",
			call:         func() error { _, err := s.client.ObjectGetBytes(ctx, "b", "o"); return err },
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name: "StreamCreateOrUpdate",
			call: func() error {
				return s.client.StreamCreateOrUpdate(ctx, jetstream.StreamConfig{Name: "S"})
			},
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name: "ConsumerCreateOrUpdate",
			call: func() error {
				return s.client.ConsumerCreateOrUpdate(ctx, "S", jetstream.ConsumerConfig{})
			},
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
		{
			name:         "StreamInfo",
			call:         func() error { _, err := s.client.StreamInfo(ctx, "S"); return err },
			validateFunc: func(err error) { s.ErrorIs(err, client.ErrNotConnected) },
		},
	}

	for _, tc := range tests {
		s.Run(tc.name+" before Connect returns ErrNotConnected", func() {
			client.SetJetStream(s.client, nil)
			tc.validateFunc(tc.call())
		})
	}
}

func (s *ConnectionPublicTestSuite) TestGoneHandle() {
	ctx := context.Background()

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "a bucket that is gone is asked for again at the next call",
			validateFunc: func() {
				kv := mocks.NewMockKeyValue(s.mockCtrl)
				gomock.InOrder(
					kv.EXPECT().Get(gomock.Any(), "k").Return(nil, jetstream.ErrNoStreamResponse),
					kv.EXPECT().Get(gomock.Any(), "k").Return(nil, jetstream.ErrKeyNotFound),
				)
				s.mockJS.EXPECT().KeyValue(gomock.Any(), "b").Return(kv, nil).Times(2)

				_, err := s.client.KVGet(ctx, "b", "k")
				s.ErrorIs(err, jetstream.ErrNoStreamResponse)
				_, err = s.client.KVGet(ctx, "b", "k")
				s.ErrorIs(err, jetstream.ErrKeyNotFound)
			},
		},
		{
			name: "an object store that is gone is asked for again at the next call",
			validateFunc: func() {
				store := mocks.NewMockObjectStore(s.mockCtrl)
				gomock.InOrder(
					store.EXPECT().
						GetInfo(gomock.Any(), "o").
						Return(nil, jetstream.ErrBucketNotFound),
					store.EXPECT().GetInfo(gomock.Any(), "o").Return(&jetstream.ObjectInfo{}, nil),
				)
				s.mockJS.EXPECT().ObjectStore(gomock.Any(), "b").Return(store, nil).Times(2)

				_, err := s.client.ObjectGetBytes(ctx, "b", "o")
				s.ErrorIs(err, jetstream.ErrBucketNotFound)
				_, err = s.client.ObjectGetBytes(ctx, "b", "o")
				s.NoError(err)
			},
		},
		{
			name: "a stream that is gone is asked for again at the next call",
			validateFunc: func() {
				stream := mocks.NewMockStream(s.mockCtrl)
				gomock.InOrder(
					stream.EXPECT().Info(gomock.Any()).Return(nil, jetstream.ErrStreamNotFound),
					stream.EXPECT().
						OrderedConsumer(gomock.Any(), gomock.Any()).
						Return(nil, jetstream.ErrStreamNotFound),
					stream.EXPECT().
						GetMsg(gomock.Any(), uint64(1)).
						Return(nil, jetstream.ErrMsgNotFound),
				)
				s.mockJS.EXPECT().Stream(gomock.Any(), "S").Return(stream, nil).Times(3)

				_, err := s.client.StreamInfo(ctx, "S")
				s.ErrorIs(err, jetstream.ErrStreamNotFound)
				_, err = s.client.StreamRead(ctx, "S", 0, 1)
				s.ErrorIs(err, jetstream.ErrStreamNotFound)
				_, err = s.client.StreamGetMsg(ctx, "S", 1)
				s.ErrorIs(err, jetstream.ErrMsgNotFound)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *ConnectionPublicTestSuite) TestJetStream() {
	tests := []struct {
		name         string
		setup        func()
		validateFunc func(jetstream.JetStream, error)
	}{
		{
			name:  "when connected returns the JetStream API of the connection",
			setup: func() {},
			validateFunc: func(js jetstream.JetStream, err error) {
				s.NoError(err)
				s.Same(s.mockJS, js)
			},
		},
		{
			name:  "when not connected returns ErrNotConnected",
			setup: func() { client.SetJetStream(s.client, nil) },
			validateFunc: func(js jetstream.JetStream, err error) {
				s.ErrorIs(err, client.ErrNotConnected)
				s.Nil(js)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			tc.setup()
			tc.validateFunc(s.client.JetStream())
		})
	}
}

func (s *ConnectionPublicTestSuite) TestConnection() {
	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns each read of the connection",
			validateFunc: func() {
				s.mockNATS.EXPECT().ConnectedURLRedacted().Return("nats://192.0.2.1:4222")
				s.mockNATS.EXPECT().ConnectedServerName().Return("nats-1")
				s.mockNATS.EXPECT().ConnectedServerID().Return("NID1")
				s.mockNATS.EXPECT().ConnectedAddr().Return("192.0.2.1:4222")
				s.mockNATS.EXPECT().ConnectedServerVersion().Return("2.15.3")
				s.mockNATS.EXPECT().DiscoveredServers().Return([]string{"nats://192.0.2.2:4222"})

				s.Equal(client.Connection{
					Configured: []string{"nats://localhost:4222"},
					URL:        "nats://192.0.2.1:4222",
					ServerName: "nats-1",
					ServerID:   "NID1",
					Addr:       "192.0.2.1:4222",
					Version:    "2.15.3",
					Known:      []string{"nats://192.0.2.2:4222"},
				}, s.client.Connection())
			},
		},
		{
			name: "before Connect has only the configured URL",
			validateFunc: func() {
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{"nats://127.0.0.1:4222"},
				})

				s.Equal(
					client.Connection{Configured: []string{"nats://127.0.0.1:4222"}},
					c.Connection(),
				)
			},
		},
		{
			name: "before Connect has each URL of the list, with no user",
			validateFunc: func() {
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{
						"nats://alice:example-password@nats-1.example.com:4222",
						"tls://nats-2.example.com:4222",
					},
				})

				s.Equal(client.Connection{Configured: []string{
					"nats://nats-1.example.com:4222",
					"tls://nats-2.example.com:4222",
				}}, c.Connection())
			},
		},
		{
			name: "with no options is empty",
			validateFunc: func() {
				s.Equal(client.Connection{}, client.New(nil, nil).Connection())
			},
		},
		{
			name: "on a server has the configured URL, the name, the ID and the address",
			validateFunc: func() {
				srv := startServer(s.T(), &server.Options{
					ServerName: "nats-1",
					Host:       "127.0.0.1",
					Port:       -1,
				})
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{srv.ClientURL()},
				})
				s.Require().NoError(c.Connect(context.Background()))

				s.Equal(client.Connection{
					Configured: []string{srv.ClientURL()},
					URL:        srv.ClientURL(),
					ServerName: "nats-1",
					ServerID:   srv.ID(),
					Addr:       srv.Addr().String(),
					Version:    server.VERSION,
					Known:      []string{},
				}, c.Connection())

				c.Close()
				s.Equal(client.Connection{Configured: []string{srv.ClientURL()}}, c.Connection())
			},
		},
		{
			name: "in a cluster has the other servers, and after its server stops the new one and the reconnect",
			validateFunc: func() {
				servers := startCluster(s.T(), "nats-1", "nats-2", "nats-3")
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs:      []string{servers[1].ClientURL()},
					Reconnect: client.ReconnectOptions{Wait: 10 * time.Millisecond},
				})
				s.Require().NoError(c.Connect(context.Background()))
				s.T().Cleanup(c.Close)

				s.Eventually(func() bool { return len(c.Connection().Known) == 2 },
					5*time.Second, 10*time.Millisecond)
				before := c.Connection()
				s.Equal("nats-2", before.ServerName)
				s.ElementsMatch(
					[]string{servers[0].ClientURL(), servers[2].ClientURL()},
					before.Known,
				)
				s.Zero(before.ReconnectedAt)

				stopped := time.Now()
				servers[1].Shutdown()
				s.Eventually(func() bool {
					after := c.Connection()
					return after.ServerName != "" && !after.ReconnectedAt.IsZero()
				}, 5*time.Second, 10*time.Millisecond)
				after := c.Connection()
				s.Contains([]string{"nats-1", "nats-3"}, after.ServerName)
				s.Contains([]string{servers[0].ClientURL(), servers[2].ClientURL()}, after.URL)
				s.False(after.ReconnectedAt.Before(stopped))
			},
		},
		{
			name: "a token or a user and a password in a URL is in no field",
			validateFunc: func() {
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{"nats://s3cret-token@192.0.2.1:4222"},
				})
				c.NC = s.mockNATS
				client.SetJetStream(c, s.mockJS)
				s.mockNATS.EXPECT().
					ConnectedURLRedacted().
					Return("nats://s3cret-token@192.0.2.1:4222")
				s.mockNATS.EXPECT().ConnectedServerName().Return("nats-1")
				s.mockNATS.EXPECT().ConnectedServerID().Return("NID1")
				s.mockNATS.EXPECT().ConnectedAddr().Return("192.0.2.1:4222")
				s.mockNATS.EXPECT().ConnectedServerVersion().Return("2.15.3")
				s.mockNATS.EXPECT().DiscoveredServers().Return([]string{
					"nats://alice:example-password@192.0.2.2:4222",
					"nats://s3cret-token@192.0.2.3 4222",
				})

				conn := c.Connection()
				s.Equal(client.Connection{
					Configured: []string{"nats://192.0.2.1:4222"},
					URL:        "nats://192.0.2.1:4222",
					ServerName: "nats-1",
					ServerID:   "NID1",
					Addr:       "192.0.2.1:4222",
					Version:    "2.15.3",
					Known:      []string{"nats://192.0.2.2:4222", "192.0.2.3 4222"},
				}, conn)
				for _, secret := range []string{"s3cret-token", "alice", "example-password"} {
					s.NotContains(fmt.Sprintf("%#v", conn), secret)
				}
			},
		},
		{
			name: "on a server with a token in the URL no field has the token",
			validateFunc: func() {
				srv := startServer(s.T(), &server.Options{
					Host:          "127.0.0.1",
					Port:          -1,
					Authorization: "s3cret-token",
				})
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{
						fmt.Sprintf(
							"nats://s3cret-token@127.0.0.1:%d",
							srv.Addr().(*net.TCPAddr).Port,
						),
					},
				})
				s.Require().NoError(c.Connect(context.Background()))
				s.T().Cleanup(c.Close)

				conn := c.Connection()
				s.Equal(srv.ClientURL(), conn.URL)
				s.Equal([]string{srv.ClientURL()}, conn.Configured)
				s.NotContains(fmt.Sprintf("%#v", conn), "s3cret-token")
			},
		},
		{
			name: "with a user and a password no field has either",
			validateFunc: func() {
				srv := startServer(s.T(), &server.Options{
					Host:     "127.0.0.1",
					Port:     -1,
					Username: "alice",
					Password: "example-password",
				})
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{srv.ClientURL()},
					Auth: client.AuthOptions{
						AuthType: client.UserPassAuth,
						Username: "alice",
						Password: "example-password",
					},
				})
				s.Require().NoError(c.Connect(context.Background()))
				s.T().Cleanup(c.Close)

				conn := c.Connection()
				s.Require().NotEmpty(conn.URL)
				s.NotContains(fmt.Sprintf("%#v", conn), "example-password")
				s.NotContains(fmt.Sprintf("%#v", conn), "alice")
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			tc.validateFunc()
		})
	}
}

func TestConnectionPublicTestSuite(t *testing.T) {
	suite.Run(t, new(ConnectionPublicTestSuite))
}

// syncBuffer is a bytes.Buffer that the handlers of the connection, which
// run in their own goroutine, and the test can use at the same time.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(
	p []byte,
) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// subscribe subscribes to a subject and unsubscribes at once.
func subscribe(
	ctx context.Context,
	c *client.Client,
) error {
	sub, err := c.Subscribe(ctx, "x", func(context.Context, *nats.Msg) {})
	if err != nil {
		return err
	}

	return sub.Unsubscribe()
}

// isClosedOrNotConnected reports whether err is the result of a call that
// raced a Close.
func isClosedOrNotConnected(
	err error,
) bool {
	return errors.Is(err, client.ErrNotConnected) ||
		errors.Is(err, nats.ErrConnectionClosed) ||
		errors.Is(err, nats.ErrBadSubscription)
}

// startServer starts a NATS server with opts, and waits until it takes
// connections. The cleanup of t stops it.
func startServer(
	t *testing.T,
	opts *server.Options,
) *server.Server {
	t.Helper()
	srv, err := server.NewServer(opts)
	require.NoError(t, err)
	srv.Start()
	require.True(t, srv.ReadyForConnections(5*time.Second))
	t.Cleanup(srv.Shutdown)

	return srv
}

// slowProxy forwards each connection to addr, and holds each chunk for delay in
// each direction, as a slow link does. It returns the URL of the proxy. The
// cleanup of t stops it.
func slowProxy(
	t *testing.T,
	addr string,
	delay time.Duration,
) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	relay := func(dst, src net.Conn) {
		defer func() { _ = dst.Close() }()
		defer func() { _ = src.Close() }()
		buf := make([]byte, 32*1024)
		for {
			n, err := src.Read(buf)
			if err != nil {
				return
			}
			time.Sleep(delay)
			if _, err := dst.Write(buf[:n]); err != nil {
				return
			}
		}
	}
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", addr)
			if err != nil {
				_ = in.Close()

				continue
			}
			go relay(out, in)
			go relay(in, out)
		}
	}()

	return "nats://" + ln.Addr().String()
}

// startCluster starts a cluster of a server for each of names, each on free
// ports, and waits until each has a route to each other one. The cleanup of t
// stops them.
func startCluster(
	t *testing.T,
	names ...string,
) []*server.Server {
	t.Helper()
	cluster := func(name string, routes []*url.URL) *server.Options {
		return &server.Options{
			ServerName: name,
			Host:       "127.0.0.1",
			Port:       -1,
			Cluster:    server.ClusterOpts{Name: "c", Host: "127.0.0.1", Port: -1},
			Routes:     routes,
		}
	}
	seed := startServer(t, cluster(names[0], nil))
	routes := server.RoutesFromStr(fmt.Sprintf("nats://%s", seed.ClusterAddr()))
	servers := make([]*server.Server, 0, len(names))
	servers = append(servers, seed)
	for _, name := range names[1:] {
		servers = append(servers, startServer(t, cluster(name, routes)))
	}
	require.Eventually(t, func() bool {
		for _, srv := range servers {
			if srv.NumRemotes() != len(servers)-1 {
				return false
			}
		}

		return true
	}, 5*time.Second, 10*time.Millisecond)

	return servers
}

// connectJetStream starts a NATS server with JetStream on a free port, and
// returns a client that is connected to it. The cleanup of t closes the
// client and stops the server.
func connectJetStream(
	t *testing.T,
) *client.Client {
	t.Helper()
	srv := startServer(t, &server.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
	})

	c := client.New(slog.New(slog.DiscardHandler), &client.Options{
		URLs: []string{srv.ClientURL()},
	})
	require.NoError(t, c.Connect(context.Background()))
	t.Cleanup(c.Close)

	return c
}
