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

package client_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.uber.org/mock/gomock"

	"github.com/osapi-io/nats-client/pkg/client"
	"github.com/osapi-io/nats-client/pkg/client/mocks"
)

type ConnectPublicTestSuite struct {
	suite.Suite

	mockCtrl *gomock.Controller
	mockNATS *mocks.MockNATSConnector
	client   *client.Client

	// release ends a dial of the mock that waits on it.
	release chan struct{}
	// closedConn closes when the mock connection is closed.
	closedConn chan struct{}
}

func (s *ConnectPublicTestSuite) SetupTest() {
	s.mockCtrl = gomock.NewController(s.T())
	s.mockNATS = mocks.NewMockNATSConnector(s.mockCtrl)
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	opts := &client.Options{
		URLs: []string{"nats://localhost:4222"},
		Auth: client.AuthOptions{AuthType: client.NoAuth},
		Name: "test-client",
	}
	s.client = client.New(logger, opts)
	s.client.NC = s.mockNATS
	s.release = make(chan struct{})
	s.closedConn = make(chan struct{})
}

func (s *ConnectPublicTestSuite) SetupSubTest() {
	s.SetupTest()
}

func (s *ConnectPublicTestSuite) TearDownTest() {
	s.mockCtrl.Finish()
}

func (s *ConnectPublicTestSuite) TestConnect() {
	// capture makes the mock connector record the URL and the options of
	// the dial in got, and gives Connect a mock JetStream API.
	capture := func(_ context.CancelFunc, got *nats.Options) {
		s.mockNATS.EXPECT().
			Connect(gomock.Any(), gomock.Any()).
			DoAndReturn(func(u string, natsOpts ...nats.Option) (*nats.Conn, error) {
				got.Url = u
				for _, o := range natsOpts {
					s.NoError(o(got))
				}

				return &nats.Conn{}, nil
			})
		s.stubJetStream()
	}
	// logs is what the client of the handler rows logs.
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	// debugLogs is what the client of the auth rows logs, at each level, so
	// that a row can check that no secret is in a log field.
	var debugLogs bytes.Buffer
	debugLogger := slog.New(
		slog.NewTextHandler(&debugLogs, &slog.HandlerOptions{Level: slog.LevelDebug}),
	)
	captureDebug := func(cancel context.CancelFunc, got *nats.Options) {
		debugLogs.Reset()
		capture(cancel, got)
	}
	// creds is the content of a credentials file of user. The server checks
	// the JWT, not the client, so it is only the shape of one.
	user, err := nkeys.CreateUser()
	s.Require().NoError(err)
	seed, err := user.Seed()
	s.Require().NoError(err)
	userJWT := "eyJhbGciOiJlZDI1NTE5LW5rZXkifQ.eyJzdWIiOiJVQUxJQ0UifQ.c2lnbmF0dXJl"
	creds := []byte(fmt.Sprintf(
		"-----BEGIN NATS USER JWT-----\n%s\n------END NATS USER JWT------\n\n"+
			"-----BEGIN USER NKEY SEED-----\n%s\n------END USER NKEY SEED------\n",
		userJWT, seed,
	))
	// reconnectSrv and reconnectLogs are the server and the logs of the
	// reconnect row.
	var reconnectSrv *server.Server
	var reconnectLogs syncBuffer
	// tokenPort is the port of the server of the token row.
	var tokenPort int
	// cluster is the cluster of the row of a cluster.
	var cluster []*server.Server

	tests := []struct {
		name     string
		authType client.AuthType
		ctx      func() (context.Context, context.CancelFunc)
		// opts, when set, makes a new client with these options and the
		// mock connector, in place of the suite's client.
		opts   *client.Options
		logger *slog.Logger
		// client, when set, gives a client of a real NATS server.
		client       func() *client.Client
		mockSetup    func(cancel context.CancelFunc, got *nats.Options)
		validateFunc func(c *client.Client, err error, got nats.Options)
	}{
		{
			name:     "successfully connects (NoAuth)",
			authType: client.NoAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(&nats.Conn{}, nil).
					Times(1)
				originalGetJetStream := client.GetJetStream
				client.GetJetStream = func(_ *nats.Conn) (jetstream.JetStream, error) {
					return mocks.NewMockJetStream(s.mockCtrl), nil
				}
				s.T().Cleanup(func() { client.GetJetStream = originalGetJetStream })
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.NoError(err)
			},
		},
		{
			name:     "successfully connects (UserPassAuth)",
			authType: client.UserPassAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(&nats.Conn{}, nil).
					Times(1)
				originalGetJetStream := client.GetJetStream
				client.GetJetStream = func(_ *nats.Conn) (jetstream.JetStream, error) {
					return mocks.NewMockJetStream(s.mockCtrl), nil
				}
				s.T().Cleanup(func() { client.GetJetStream = originalGetJetStream })
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.NoError(err)
			},
		},
		{
			name:     "successfully connects (NKeyAuth)",
			authType: client.NKeyAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				tempDir := s.T().TempDir()
				tempFile := fmt.Sprintf("%s/test.nkey", tempDir)

				validSeed := []byte("SUAJT6TKTZNOL3IR2G6FTLZOKM2YSJVD7BL4TUSZCAMHISXNN2DHHXTS4Q")
				err := os.WriteFile(tempFile, validSeed, 0o644)
				require.NoError(s.T(), err)

				client.OptionsOf(s.client).Auth.NKeyFile = tempFile

				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(&nats.Conn{}, nil).
					Times(1)
				originalGetJetStream := client.GetJetStream
				client.GetJetStream = func(_ *nats.Conn) (jetstream.JetStream, error) {
					return mocks.NewMockJetStream(s.mockCtrl), nil
				}
				s.T().Cleanup(func() { client.GetJetStream = originalGetJetStream })
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.NoError(err)
			},
		},
		{
			name:     "an injected KeyPair needs no seed file",
			authType: client.NKeyAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				mockKP := mocks.NewMockKeyPair(s.mockCtrl)
				mockKP.EXPECT().PublicKey().Return("test-pub-key", nil)
				client.SetKeyPair(s.client, mockKP)
				client.OptionsOf(s.client).Auth.NKeyFile = filepath.Join(
					s.T().TempDir(),
					"no-such.nkey",
				)

				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(&nats.Conn{}, nil)
				originalGetJetStream := client.GetJetStream
				client.GetJetStream = func(_ *nats.Conn) (jetstream.JetStream, error) {
					return mocks.NewMockJetStream(s.mockCtrl), nil
				}
				s.T().Cleanup(func() { client.GetJetStream = originalGetJetStream })
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.NoError(err)
			},
		},
		{
			name:     "NKeyAuth signing callback invokes KeyPair Sign",
			authType: client.NKeyAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				mockKP := mocks.NewMockKeyPair(s.mockCtrl)
				mockKP.EXPECT().
					PublicKey().
					Return("test-pub-key", nil).
					Times(1)
				mockKP.EXPECT().
					Sign([]byte("test-nonce")).
					Return([]byte("signed-data"), nil).
					Times(1)

				client.SetKeyPair(s.client, mockKP)

				tempDir := s.T().TempDir()
				tempFile := fmt.Sprintf("%s/test.nkey", tempDir)

				validSeed := []byte("SUAJT6TKTZNOL3IR2G6FTLZOKM2YSJVD7BL4TUSZCAMHISXNN2DHHXTS4Q")
				err := os.WriteFile(tempFile, validSeed, 0o644)
				require.NoError(s.T(), err)

				client.OptionsOf(s.client).Auth.NKeyFile = tempFile

				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ string, opts ...nats.Option) (*nats.Conn, error) {
						natsOpts := &nats.Options{}
						for _, opt := range opts {
							err := opt(natsOpts)
							s.NoError(err)
						}
						sig, sigErr := natsOpts.SignatureCB([]byte("test-nonce"))
						s.NoError(sigErr)
						s.Equal([]byte("signed-data"), sig)
						return &nats.Conn{}, nil
					}).
					Times(1)
				originalGetJetStream := client.GetJetStream
				client.GetJetStream = func(_ *nats.Conn) (jetstream.JetStream, error) {
					return mocks.NewMockJetStream(s.mockCtrl), nil
				}
				s.T().Cleanup(func() { client.GetJetStream = originalGetJetStream })
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.NoError(err)
			},
		},
		{
			name:     "successfully connects (CredsAuth)",
			authType: client.CredsAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				creds := fmt.Sprintf("%s/user.creds", s.T().TempDir())
				require.NoError(s.T(), os.WriteFile(creds, []byte("creds"), 0o600))
				client.OptionsOf(s.client).Auth.CredsFile = creds

				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(&nats.Conn{}, nil).
					Times(1)
				originalGetJetStream := client.GetJetStream
				client.GetJetStream = func(_ *nats.Conn) (jetstream.JetStream, error) {
					return mocks.NewMockJetStream(s.mockCtrl), nil
				}
				s.T().Cleanup(func() { client.GetJetStream = originalGetJetStream })
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.NoError(err)
			},
		},
		{
			name:     "fails to read creds file",
			authType: client.CredsAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				client.OptionsOf(s.client).Auth.CredsFile = "/invalid/path"
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(err.Error(), "failed to read creds file")
			},
		},
		{
			name: "CredsAuth with Creds sends the JWT and signs with the seed, and logs neither",
			opts: &client.Options{
				URLs: []string{"nats://localhost:4222"},
				Auth: client.AuthOptions{AuthType: client.CredsAuth, Creds: creds},
			},
			logger:    debugLogger,
			mockSetup: captureDebug,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				jwt, err := got.UserJWT()
				s.Require().NoError(err)
				s.Equal(userJWT, jwt)
				sig, err := got.SignatureCB([]byte("nonce"))
				s.Require().NoError(err)
				s.NoError(user.Verify([]byte("nonce"), sig))
				s.Contains(debugLogs.String(), "auth_type=creds")
				s.NotContains(debugLogs.String(), userJWT)
				s.NotContains(debugLogs.String(), string(seed))
			},
		},
		{
			name: "CredsAuth with Creds and CredsFile is refused",
			opts: &client.Options{
				URLs: []string{"nats://localhost:4222"},
				Auth: client.AuthOptions{
					AuthType:  client.CredsAuth,
					Creds:     creds,
					CredsFile: "/etc/nats/user.creds",
				},
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.EqualError(err, "give CredsFile or Creds, not both")
			},
		},
		{
			name: "TokenAuth sends the token, and does not log it",
			opts: &client.Options{
				URLs: []string{"nats://localhost:4222"},
				Auth: client.AuthOptions{AuthType: client.TokenAuth, Token: "s3cr3t-token"},
			},
			logger:    debugLogger,
			mockSetup: captureDebug,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				s.Equal("s3cr3t-token", got.Token)
				s.Contains(debugLogs.String(), "auth_type=token")
				s.NotContains(debugLogs.String(), "s3cr3t-token")
			},
		},
		{
			name:     "fails to read NKey file",
			authType: client.NKeyAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				client.OptionsOf(s.client).Auth.NKeyFile = "/invalid/path"
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(err.Error(), "failed to read nkey seed file")
			},
		},
		{
			name:     "fails to parse NKey seed",
			authType: client.NKeyAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				tempDir := s.T().TempDir()
				tempFile := fmt.Sprintf("%s/test.nkey", tempDir)

				err := os.WriteFile(tempFile, []byte("invalid-seed"), 0o644)
				require.NoError(s.T(), err)

				client.OptionsOf(s.client).Auth.NKeyFile = tempFile
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(err.Error(), "failed to parse nkey seed")
			},
		},
		{
			name:      "unsupported authentication method",
			authType:  client.AuthType(999),
			mockSetup: func(context.CancelFunc, *nats.Options) {},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(err.Error(), "unsupported authentication method")
			},
		},
		{
			name:     "fails to get public key from nkey",
			authType: client.NKeyAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				tempDir := s.T().TempDir()
				tempFile := fmt.Sprintf("%s/test.nkey", tempDir)

				invalidSeed := []byte("INVALIDSEEDDATA")
				err := os.WriteFile(tempFile, invalidSeed, 0o644)
				require.NoError(s.T(), err)

				client.OptionsOf(s.client).Auth.NKeyFile = tempFile
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(err.Error(), "failed to parse nkey seed")
			},
		},
		{
			name:     "fails to get public key from nkey",
			authType: client.NKeyAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				mockKP := mocks.NewMockKeyPair(s.mockCtrl)
				mockKP.EXPECT().
					PublicKey().
					Return("", errors.New("simulated public key failure")).
					Times(1)

				client.SetKeyPair(s.client, mockKP)

				tempDir := s.T().TempDir()
				tempFile := fmt.Sprintf("%s/test.nkey", tempDir)

				validSeed := []byte("SUAJT6TKTZNOL3IR2G6FTLZOKM2YSJVD7BL4TUSZCAMHISXNN2DHHXTS4Q")
				err := os.WriteFile(tempFile, validSeed, 0o644)
				require.NoError(s.T(), err)

				client.OptionsOf(s.client).Auth.NKeyFile = tempFile
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(
					err.Error(),
					"failed to get public key from nkey: simulated public key failure",
				)
			},
		},
		{
			name:     "error connecting to NATS",
			authType: client.NoAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(nil, errors.New("nats: connection error")).
					Times(1)
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(err.Error(), "error connecting to nats: nats: connection error")
			},
		},
		{
			name:     "error enabling JetStream",
			authType: client.NoAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(&nats.Conn{}, nil).
					Times(1)
				// The connection that JetStream fails on is closed, not leaked.
				s.mockNATS.EXPECT().Close().Times(1)

				// Override GetJetStream to simulate an error
				originalGetJetStream := client.GetJetStream
				client.GetJetStream = func(_ *nats.Conn) (jetstream.JetStream, error) {
					return nil, errors.New("error enabling jetstream")
				}
				s.T().Cleanup(func() { client.GetJetStream = originalGetJetStream })
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(err.Error(), "error enabling jetstream")
			},
		},
		{
			name:     "with nil options and a nil logger returns ErrNoOptions",
			authType: client.NoAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				s.client = client.New(nil, nil)
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorIs(err, client.ErrNoOptions)
			},
		},
		{
			name:     "a second Connect without Close returns ErrConnected",
			authType: client.NoAuth,
			mockSetup: func(context.CancelFunc, *nats.Options) {
				client.SetJetStream(s.client, mocks.NewMockJetStream(s.mockCtrl))
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorIs(err, client.ErrConnected)
			},
		},
		{
			name: "a ctx that already ended dials nothing",
			ctx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()

				return ctx, cancel
			},
			mockSetup: func(context.CancelFunc, *nats.Options) {},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorIs(err, context.Canceled)
				s.Nil(client.JetStreamOf(s.client))
			},
		},
		{
			name: "the deadline of ctx is the dial timeout",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 300*time.Millisecond)
			},
			mockSetup: func(_ context.CancelFunc, got *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ string, natsOpts ...nats.Option) (*nats.Conn, error) {
						for _, o := range natsOpts {
							s.NoError(o(got))
						}

						return &nats.Conn{}, nil
					})
				s.stubJetStream()
			},
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.NoError(err)
				s.Positive(got.Timeout)
				s.LessOrEqual(got.Timeout, 300*time.Millisecond)
			},
		},
		{
			name: "a ctx that ends while the dial runs closes the connection",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			mockSetup: func(cancel context.CancelFunc, _ *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					DoAndReturn(func(string, ...nats.Option) (*nats.Conn, error) {
						cancel()

						return &nats.Conn{}, nil
					})
				s.expectClose()
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorIs(err, context.Canceled)
				s.Nil(client.JetStreamOf(s.client))
				<-s.closedConn
			},
		},
		{
			name: "a ctx that ends returns at once, and the late connection is closed",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			mockSetup: func(cancel context.CancelFunc, _ *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					DoAndReturn(func(string, ...nats.Option) (*nats.Conn, error) {
						cancel()
						<-s.release

						return &nats.Conn{}, nil
					})
				s.expectClose()
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				// Connect returned while the dial still waits.
				s.ErrorIs(err, context.Canceled)
				s.Nil(client.JetStreamOf(s.client))
				s.ErrorIs(s.client.Connect(context.Background()), client.ErrConnected)

				close(s.release)
				<-s.closedConn
			},
		},
		{
			name: "Close while the dial runs ends Connect, and closes the late connection",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			mockSetup: func(context.CancelFunc, *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					DoAndReturn(func(string, ...nats.Option) (*nats.Conn, error) {
						// Close does not wait for the lock of the dial.
						s.client.Close()
						<-s.release

						return &nats.Conn{}, nil
					})
				s.expectClose()
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorIs(err, context.Canceled)
				s.Nil(client.JetStreamOf(s.client))

				close(s.release)
				<-s.closedConn
			},
		},
		{
			name: "a Close after the dial returned, before Connect ends, closes the connection",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			mockSetup: func(context.CancelFunc, *nats.Options) {
				s.T().Cleanup(client.SetAfterDial(s.client.Close))
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(&nats.Conn{}, nil)
				s.expectClose()
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorIs(err, context.Canceled)
				s.Nil(client.JetStreamOf(s.client))
				<-s.closedConn
			},
		},
		{
			name: "a failed dial after ctx ended closes nothing",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			mockSetup: func(cancel context.CancelFunc, _ *nats.Options) {
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					DoAndReturn(func(string, ...nats.Option) (*nats.Conn, error) {
						cancel()
						<-s.release
						defer close(s.closedConn)

						return nil, errors.New("no servers available")
					})
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorIs(err, context.Canceled)

				close(s.release)
				<-s.closedConn
			},
		},
		{
			name: "an error of GetJetStream closes the connection and is returned",
			mockSetup: func(context.CancelFunc, *nats.Options) {
				originalGetJetStream := client.GetJetStream
				client.GetJetStream = func(_ *nats.Conn) (jetstream.JetStream, error) {
					return nil, errors.New("simulated JetStream error")
				}
				s.T().Cleanup(func() { client.GetJetStream = originalGetJetStream })

				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(&nats.Conn{}, nil).
					Times(1)
				s.mockNATS.EXPECT().Close().Times(1)
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
				s.Contains(err.Error(), "simulated JetStream error")
			},
		},
		{
			name:      "the zero value of Reconnect tries forever, DefaultReconnectWait apart",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				s.Equal(-1, got.MaxReconnect)
				s.Equal(client.DefaultReconnectWait, got.ReconnectWait)
				s.False(got.RetryOnFailedConnect)
			},
		},
		{
			name: "the Reconnect options set the tries, the wait and the first connect",
			opts: &client.Options{
				URLs: []string{"nats://localhost:4222"},
				Reconnect: client.ReconnectOptions{
					MaxAttempts:       3,
					Wait:              time.Second,
					RetryFirstConnect: true,
				},
			},
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				s.Equal(3, got.MaxReconnect)
				s.Equal(time.Second, got.ReconnectWait)
				s.True(got.RetryOnFailedConnect)
			},
		},
		{
			name: "dials the URLs of the list as the one list that nats.go takes",
			opts: &client.Options{URLs: []string{
				"nats://nats-1.example.com:4222",
				"nats://nats-2.example.com:4222",
				"tls://nats-3.example.com:4222",
			}},
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				s.Equal(
					"nats://nats-1.example.com:4222,nats://nats-2.example.com:4222,"+
						"tls://nats-3.example.com:4222",
					got.Url,
				)
			},
		},
		{
			name: "refuses an empty list of URLs, and dials nothing",
			opts: &client.Options{},
			mockSetup: func(context.CancelFunc, *nats.Options) {
				// A dial would fail with an error that is not ErrNoURLs.
				s.mockNATS.EXPECT().
					Connect(gomock.Any(), gomock.Any()).
					Return(nil, errors.New("dialed")).
					AnyTimes()
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorIs(err, client.ErrNoURLs)
			},
		},
		{
			name: "logs each URL of the list, with no user, password or token",
			opts: &client.Options{URLs: []string{
				"nats://alice:example-password@nats-1.example.com:4222",
				"nats://s3cret-token@nats-2.example.com:4222",
			}},
			logger:    debugLogger,
			mockSetup: captureDebug,
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				s.Contains(
					debugLogs.String(),
					"urls=nats://nats-1.example.com:4222,nats://nats-2.example.com:4222",
				)
				for _, secret := range []string{"alice", "example-password", "s3cret-token"} {
					s.NotContains(debugLogs.String(), secret)
				}
			},
		},
		{
			name: "on a server, a list of one URL connects to it",
			client: func() *client.Client {
				srv := startServer(s.T(), &server.Options{Host: "127.0.0.1", Port: -1})

				return client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{srv.ClientURL()},
				})
			},
			validateFunc: func(c *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				s.Equal(c.Connection().Configured, []string{c.Connection().URL})
				c.Close()
			},
		},
		{
			name: "an in-process server with no listener connects in memory, with no URL",
			client: func() *client.Client {
				srv := startServer(s.T(), &server.Options{ServerName: "nats-mem", DontListen: true})

				return client.New(slog.New(slog.DiscardHandler), &client.Options{
					InProcessServer: srv,
				})
			},
			validateFunc: func(c *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				s.Equal("nats-mem", c.Connection().ServerName)
				c.Close()
			},
		},
		{
			name: "with a list of three where one server runs, connects to the one that runs",
			client: func() *client.Client {
				srv := startServer(s.T(), &server.Options{Host: "127.0.0.1", Port: -1})

				return client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{freeURL(s.T()), srv.ClientURL(), freeURL(s.T())},
				})
			},
			validateFunc: func(c *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				s.Equal(c.Connection().Configured[1], c.Connection().URL)
				c.Close()
			},
		},
		{
			name: "with the list of a cluster of three, connects, and reconnects to another server after its server stops",
			client: func() *client.Client {
				servers := startCluster(s.T(), "nats-1", "nats-2", "nats-3")
				cluster = servers

				return client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{
						servers[0].ClientURL(),
						servers[1].ClientURL(),
						servers[2].ClientURL(),
					},
					Reconnect: client.ReconnectOptions{Wait: 10 * time.Millisecond},
				})
			},
			validateFunc: func(c *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				s.T().Cleanup(c.Close)
				before := c.Connection()
				for _, srv := range cluster {
					if srv.ClientURL() == before.URL {
						srv.Shutdown()
					}
				}
				s.Eventually(func() bool {
					after := c.Connection()

					return after.URL != "" && after.URL != before.URL &&
						!after.ReconnectedAt.IsZero()
				}, 5*time.Second, 10*time.Millisecond)
				s.Contains(before.Configured, c.Connection().URL)
			},
		},
		{
			name:      "dials a host name at nats://<host>:<port>",
			opts:      &client.Options{URLs: []string{"nats://nats.example:4222"}},
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				s.Equal("nats://nats.example:4222", got.Url)
			},
		},
		{
			name: "an inbox prefix starts the subject of each inbox",
			opts: &client.Options{
				URLs: []string{"nats://localhost:4222"}, InboxPrefix: "_INBOX_agent_u1",
			},
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				s.Equal("_INBOX_agent_u1", got.InboxPrefix)
			},
		},
		{
			name:      "no inbox prefix keeps the prefix of nats.go",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				s.Empty(got.InboxPrefix)
			},
		},
		{
			name:      "dials an IPv6 address in brackets",
			opts:      &client.Options{URLs: []string{"nats://[::1]:4222"}},
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				s.Equal("nats://[::1]:4222", got.Url)
			},
		},
		{
			name:      "the handlers log: a drop that the client asked for is info",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			logger:    logger,
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				logs.Reset()
				got.DisconnectedErrCB(nil, nil)
				s.Contains(logs.String(), `level=INFO msg="disconnected from NATS"`)
			},
		},
		{
			name:      "the handlers log: a drop with an error is a warning with the error",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			logger:    logger,
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				logs.Reset()
				got.DisconnectedErrCB(nil, errors.New("eof"))
				s.Contains(logs.String(), `level=WARN msg="disconnected from NATS" error=eof`)
			},
		},
		{
			name:      "the handlers log: a reconnect is info with the URL",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			logger:    logger,
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				logs.Reset()
				got.ReconnectedCB(nil)
				s.Contains(logs.String(), `level=INFO msg="reconnected to NATS" url=""`)
			},
		},
		{
			name:      "the handlers log: a close with the last error is an error",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			logger:    logger,
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				logs.Reset()
				got.ClosedCB(nil)
				s.Contains(
					logs.String(),
					`level=ERROR msg="NATS connection closed" error="nats: invalid connection"`,
				)
			},
		},
		{
			name:      "the handlers log: a close with no error is info",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			logger:    logger,
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				logs.Reset()
				got.ClosedCB(&nats.Conn{})
				s.Contains(logs.String(), `level=INFO msg="NATS connection closed"`)
			},
		},
		{
			name:      "the handlers log: an error of the server names the subject",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			logger:    logger,
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				logs.Reset()
				got.AsyncErrorCB(nil, &nats.Subscription{Subject: "jobs.x"}, nats.ErrSlowConsumer)
				s.Contains(
					logs.String(),
					`level=ERROR msg="NATS error" error="nats: slow consumer, messages dropped" subject=jobs.x`,
				)
			},
		},
		{
			name:      "the handlers log: an error with no subscription has no subject",
			opts:      &client.Options{URLs: []string{"nats://localhost:4222"}},
			logger:    logger,
			mockSetup: capture,
			validateFunc: func(_ *client.Client, err error, got nats.Options) {
				s.Require().NoError(err)
				logs.Reset()
				got.AsyncErrorCB(nil, nil, errors.New("permissions violation"))
				s.Contains(
					logs.String(),
					`level=ERROR msg="NATS error" error="permissions violation"`,
				)
			},
		},
		{
			name: "on a TLS server, a client that trusts its certificate connects with TLS",
			client: func() *client.Client {
				port, roots := startTLSServer(s.T())

				return client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{fmt.Sprintf("tls://127.0.0.1:%d", port)},
					TLS:  &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
				})
			},
			validateFunc: func(c *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				s.Contains(c.Connection().URL, "tls://")
				c.Close()
			},
		},
		{
			// The server refuses a connection with no TLS (the row below), so
			// a connection is one with TLS.
			name: "on a TLS server, a nats:// URL with Options.TLS connects with TLS",
			client: func() *client.Client {
				port, roots := startTLSServer(s.T())

				return client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{fmt.Sprintf("nats://127.0.0.1:%d", port)},
					TLS:  &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
				})
			},
			validateFunc: func(c *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				c.Close()
			},
		},
		{
			name: "on a TLS server, a client that does not trust its certificate is refused",
			client: func() *client.Client {
				port, _ := startTLSServer(s.T())

				return client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{fmt.Sprintf("tls://127.0.0.1:%d", port)},
					TLS:  &tls.Config{RootCAs: x509.NewCertPool(), MinVersion: tls.VersionTLS12},
				})
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.ErrorContains(err, "certificate")
			},
		},
		{
			name: "on a TLS server, a client with no TLS is refused",
			client: func() *client.Client {
				port, _ := startTLSServer(s.T())

				return client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{fmt.Sprintf("nats://127.0.0.1:%d", port)},
				})
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Error(err)
			},
		},
		{
			name: "on a server, a call while the client closes and connects is its result or ErrNotConnected",
			client: func() *client.Client {
				srv := startServer(
					s.T(),
					&server.Options{
						Host:      "127.0.0.1",
						Port:      -1,
						JetStream: true,
						StoreDir:  s.T().TempDir(),
					},
				)
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{srv.ClientURL()},
				})
				s.T().Cleanup(c.Close)

				return c
			},
			validateFunc: func(c *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				ctx := context.Background()
				stop := make(chan struct{})
				var calls sync.WaitGroup
				var mu sync.Mutex
				var unexpected []error

				calls.Add(1)
				go func() {
					defer calls.Done()
					for {
						select {
						case <-stop:
							return
						default:
						}
						_ = c.Connection()
						for _, err := range []error{
							c.PublishCore(ctx, "x", []byte("y")),
							subscribe(ctx, c),
						} {
							if err != nil && !isClosedOrNotConnected(err) {
								mu.Lock()
								unexpected = append(unexpected, err)
								mu.Unlock()
							}
						}
					}
				}()

				for range 20 {
					c.Close()
					s.Require().NoError(c.Connect(context.Background()))
				}
				close(stop)
				calls.Wait()

				s.Empty(unexpected)
				s.NotEmpty(c.Connection().URL)
			},
		},
		{
			name: "on a server that wants a token, TokenAuth connects and NoAuth is refused",
			client: func() *client.Client {
				srv := startServer(s.T(), &server.Options{
					Host:          "127.0.0.1",
					Port:          -1,
					Authorization: "s3cr3t-token",
				})
				tokenPort = srv.Addr().(*net.TCPAddr).Port
				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{fmt.Sprintf("nats://127.0.0.1:%d", tokenPort)},
					Auth: client.AuthOptions{AuthType: client.TokenAuth, Token: "s3cr3t-token"},
				})
				s.T().Cleanup(c.Close)

				return c
			},
			validateFunc: func(_ *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)

				c := client.New(slog.New(slog.DiscardHandler), &client.Options{
					URLs: []string{fmt.Sprintf("nats://127.0.0.1:%d", tokenPort)},
				})
				s.ErrorIs(c.Connect(context.Background()), nats.ErrAuthorization)
			},
		},
		{
			name: "on a server, logs the drop and the reconnect when the server comes back",
			client: func() *client.Client {
				reconnectSrv = startServer(s.T(), &server.Options{Host: "127.0.0.1", Port: -1})
				c := client.New(slog.New(slog.NewTextHandler(&reconnectLogs, nil)), &client.Options{
					URLs:      []string{reconnectSrv.ClientURL()},
					Reconnect: client.ReconnectOptions{Wait: 50 * time.Millisecond},
				})
				s.T().Cleanup(c.Close)

				return c
			},
			validateFunc: func(c *client.Client, err error, _ nats.Options) {
				s.Require().NoError(err)
				port := reconnectSrv.Addr().(*net.TCPAddr).Port
				reconnectSrv.Shutdown()
				reconnectSrv.WaitForShutdown()
				s.Eventually(func() bool {
					return strings.Contains(reconnectLogs.String(), `msg="disconnected from NATS"`)
				}, 5*time.Second, 10*time.Millisecond)

				startServer(s.T(), &server.Options{Host: "127.0.0.1", Port: port})
				s.Eventually(func() bool {
					return strings.Contains(reconnectLogs.String(), `msg="reconnected to NATS"`)
				}, 5*time.Second, 10*time.Millisecond)
				s.NotEmpty(c.Connection().URL)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			client.OptionsOf(s.client).Auth.AuthType = tc.authType
			ctx, cancel := context.WithCancel(context.Background())
			if tc.ctx != nil {
				ctx, cancel = tc.ctx()
			}
			defer cancel()
			got := nats.GetDefaultOptions()
			if tc.mockSetup != nil {
				tc.mockSetup(cancel, &got)
			}

			c := s.client
			switch {
			case tc.client != nil:
				c = tc.client()
			case tc.opts != nil:
				l := tc.logger
				if l == nil {
					l = slog.Default()
				}
				c = client.New(l, tc.opts)
				c.NC = s.mockNATS
			}

			tc.validateFunc(c, c.Connect(ctx), got)
		})
	}
}

func (s *ConnectPublicTestSuite) TestGetJetStream() {
	tests := []struct {
		name         string
		mockSetup    func()
		callFunc     func() (jetstream.JetStream, error)
		validateFunc func(jetstream.JetStream, error)
	}{
		{
			name:      "returns JetStream with default implementation",
			mockSetup: func() {},
			callFunc: func() (jetstream.JetStream, error) {
				return client.GetJetStream(&nats.Conn{})
			},
			validateFunc: func(js jetstream.JetStream, err error) {
				s.NoError(err)
				s.NotNil(js)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.mockSetup()
			tc.validateFunc(tc.callFunc())
		})
	}
}

// expectClose expects one Close of the mock connection, which closes
// s.closedConn.
func (s *ConnectPublicTestSuite) expectClose() {
	s.mockNATS.EXPECT().
		Close().
		Do(func() { close(s.closedConn) }).
		Times(1)
}

// stubJetStream makes Connect get a mock JetStream API.
func (s *ConnectPublicTestSuite) stubJetStream() {
	orig := client.GetJetStream
	client.GetJetStream = func(*nats.Conn) (jetstream.JetStream, error) {
		return mocks.NewMockJetStream(s.mockCtrl), nil
	}
	s.T().Cleanup(func() { client.GetJetStream = orig })
}

func TestConnectPublicTestSuite(t *testing.T) {
	suite.Run(t, new(ConnectPublicTestSuite))
}

// startTLSServer starts a NATS server with JetStream and TLS on a free
// port, with a certificate that it makes. It returns the port and a pool
// freeURL is the URL of a port of 127.0.0.1 where no server runs.
func freeURL(
	t *testing.T,
) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = l.Close() }()

	return fmt.Sprintf("nats://%s", l.Addr())
}

// that trusts the certificate. The cleanup of t stops the server.
func startTLSServer(
	t *testing.T,
) (int, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(cert)

	srv, err := server.NewServer(&server.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
			MinVersion:   tls.VersionTLS12,
		},
	})
	require.NoError(t, err)
	srv.Start()
	require.True(t, srv.ReadyForConnections(5*time.Second))
	t.Cleanup(srv.Shutdown)

	return srv.Addr().(*net.TCPAddr).Port, roots
}

// ReconnectServerPublicTestSuite stops a real NATS server under a connected
// client and starts it again, because only a real connection shows the
// reconnect and its log.
