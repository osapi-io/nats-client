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
	"encoding/base64"
	"encoding/json"
	"io"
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

type ObjectStorePublicTestSuite struct {
	suite.Suite

	ctrl   *gomock.Controller
	js     *mocks.MockJetStream
	store  *mocks.MockObjectStore
	client *client.Client
	ctx    context.Context
}

func (s *ObjectStorePublicTestSuite) SetupTest() {
	s.ctrl = gomock.NewController(s.T())
	s.js = mocks.NewMockJetStream(s.ctrl)
	s.store = mocks.NewMockObjectStore(s.ctrl)
	s.client = client.New(slog.Default(), &client.Options{})
	client.SetJetStream(s.client, s.js)
	s.ctx = context.Background()
}

func (s *ObjectStorePublicTestSuite) SetupSubTest() {
	s.SetupTest()
}

// open makes the server return the handle of the bucket "b" once.
func (s *ObjectStorePublicTestSuite) open() {
	s.js.EXPECT().ObjectStore(gomock.Any(), "b").Return(s.store, nil)
}

func (s *ObjectStorePublicTestSuite) TestObjectStoreCreateOrUpdate() {
	cfg := jetstream.ObjectStoreConfig{Bucket: "b"}

	tests := []struct {
		name         string
		setup        func()
		validateFunc func(error)
	}{
		{
			name: "when the bucket is made keeps its handle",
			setup: func() {
				s.js.EXPECT().CreateOrUpdateObjectStore(gomock.Any(), cfg).Return(s.store, nil)
			},
			validateFunc: func(err error) {
				s.Require().NoError(err)

				// The next call uses the handle, and does not ask the server.
				s.store.EXPECT().Delete(gomock.Any(), "o").Return(nil)
				s.NoError(s.client.ObjectDelete(s.ctx, "b", "o"))
			},
		},
		{
			name: "when only the storage type differs keeps the bucket",
			setup: func() {
				s.js.EXPECT().
					CreateOrUpdateObjectStore(gomock.Any(), cfg).
					Return(nil, errStorageType)
				s.js.EXPECT().ObjectStore(gomock.Any(), "b").Return(s.store, nil)
			},
			validateFunc: func(err error) {
				s.Require().NoError(err)

				// The next call uses the handle, and does not ask the server.
				s.store.EXPECT().Delete(gomock.Any(), "o").Return(nil)
				s.NoError(s.client.ObjectDelete(s.ctx, "b", "o"))
			},
		},
		{
			name: "when the bucket that is kept cannot be read returns the error",
			setup: func() {
				s.js.EXPECT().
					CreateOrUpdateObjectStore(gomock.Any(), cfg).
					Return(nil, errStorageType)
				s.js.EXPECT().ObjectStore(gomock.Any(), "b").Return(nil, errBoom)
			},
			validateFunc: func(err error) {
				s.EqualError(err, "failed to create/update Object Store bucket b: boom")
			},
		},
		{
			name: "when the server refuses returns the error",
			setup: func() {
				s.js.EXPECT().CreateOrUpdateObjectStore(gomock.Any(), cfg).Return(nil, errBoom)
			},
			validateFunc: func(err error) {
				s.EqualError(err, "failed to create/update Object Store bucket b: boom")
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, func() {
			tc.setup()

			tc.validateFunc(s.client.ObjectStoreCreateOrUpdate(s.ctx, cfg))
		})
	}
}

func (s *ObjectStorePublicTestSuite) TestObjectPut() {
	info := &jetstream.ObjectInfo{ObjectMeta: jetstream.ObjectMeta{Name: "o"}}
	meta := jetstream.ObjectMeta{Name: "o"}
	reader := bytes.NewReader([]byte("data"))

	setup := func(st *mocks.MockObjectStore, err error) {
		st.EXPECT().Put(gomock.Any(), meta, reader).Return(info, err)
	}
	call := func(c *client.Client) (any, error) { return c.ObjectPut(s.ctx, "b", meta, reader) }

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the answer of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, nil)

				got, err := call(s.client)
				s.NoError(err)
				s.Equal(info, got)
			},
		},
		{
			name: "returns the error of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, errBoom)

				_, err := call(s.client)
				s.ErrorIs(err, errBoom)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *ObjectStorePublicTestSuite) TestObjectPutBytes() {
	info := &jetstream.ObjectInfo{ObjectMeta: jetstream.ObjectMeta{Name: "o"}}

	setup := func(st *mocks.MockObjectStore, err error) {
		st.EXPECT().PutBytes(gomock.Any(), "o", []byte("data")).Return(info, err)
	}
	call := func(c *client.Client) (any, error) {
		return c.ObjectPutBytes(s.ctx, "b", "o", []byte("data"))
	}

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the answer of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, nil)

				got, err := call(s.client)
				s.NoError(err)
				s.Equal(info, got)
			},
		},
		{
			name: "returns the error of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, errBoom)

				_, err := call(s.client)
				s.ErrorIs(err, errBoom)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

// storeObject makes the client use a NATS server with content as the object "o" of
// the bucket "b", after change changes its information. It returns a connection
// to the server.
func (s *ObjectStorePublicTestSuite) storeObject(
	content []byte,
	change func(info *jetstream.ObjectInfo),
) *nats.Conn {
	srv := startServer(s.T(), &server.Options{
		Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: s.T().TempDir(),
	})
	nc, err := nats.Connect(srv.ClientURL())
	s.Require().NoError(err)
	s.T().Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	s.Require().NoError(err)
	store, err := js.CreateObjectStore(s.ctx,
		jetstream.ObjectStoreConfig{Bucket: "b", Storage: jetstream.MemoryStorage})
	s.Require().NoError(err)
	info, err := store.PutBytes(s.ctx, "o", content)
	s.Require().NoError(err)
	if change != nil {
		change(info)
		data, err := json.Marshal(info)
		s.Require().NoError(err)
		msg := nats.NewMsg("$O.b.M." + base64.URLEncoding.EncodeToString([]byte("o")))
		msg.Header.Set(jetstream.MsgRollup, jetstream.MsgRollupSubject)
		msg.Data = data
		_, err = js.PublishMsg(s.ctx, msg)
		s.Require().NoError(err)
	}
	client.SetJetStream(s.client, js)

	return nc
}

func (s *ObjectStorePublicTestSuite) TestObjectGetBytes() {
	// info makes the bucket return info once.
	info := func(info *jetstream.ObjectInfo, err error) {
		s.open()
		s.store.EXPECT().GetInfo(gomock.Any(), "o").Return(info, err)
	}
	chunked := &jetstream.ObjectInfo{Bucket: "b", NUID: "n1", Size: 5, Chunks: 1}

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "when the object is larger than the window, it is read in parts",
			validateFunc: func() {
				content := bytes.Repeat([]byte("osapi 1.1.0\n"), 5<<20/12)
				nc := s.storeObject(content, nil)
				pulls, err := nc.SubscribeSync("$JS.API.CONSUMER.MSG.NEXT.>")
				s.Require().NoError(err)
				s.Require().NoError(nc.Flush())

				got, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.Require().NoError(err)
				s.True(bytes.Equal(content, got))

				s.Require().NoError(nc.Flush())
				count, _, err := pulls.Pending()
				s.Require().NoError(err)
				s.GreaterOrEqual(count, 5)
				for range count {
					msg, err := pulls.NextMsg(time.Second)
					s.Require().NoError(err)
					var pull struct {
						Batch int `json:"batch"`
					}
					s.Require().NoError(json.Unmarshal(msg.Data, &pull))
					s.Positive(pull.Batch)
					s.LessOrEqual(pull.Batch, 8)
				}
			},
		},
		{
			name: "when the size of the object is not possible, it is refused as short",
			validateFunc: func() {
				s.storeObject(
					[]byte("osapi"),
					func(info *jetstream.ObjectInfo) { info.Size = 1 << 62 },
				)

				_, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.ErrorIs(err, io.ErrUnexpectedEOF)
				s.ErrorContains(err, "object o has 5 of its 4611686018427387904 bytes")
			},
		},
		{
			name: "when the content does not have the digest, it is refused",
			validateFunc: func() {
				s.storeObject(
					[]byte("osapi"),
					func(info *jetstream.ObjectInfo) { info.Digest = "SHA-256=x" },
				)

				_, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.ErrorIs(err, jetstream.ErrDigestMismatch)
			},
		},
		{
			name: "when a chunk is not there, it is refused as short at once",
			validateFunc: func() {
				s.storeObject([]byte("osapi"), func(info *jetstream.ObjectInfo) { info.Chunks++ })

				_, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.ErrorIs(err, io.ErrUnexpectedEOF)
				s.ErrorContains(err, "object o has 1 of its 2 chunks")
			},
		},
		{
			// The mock refuses the consumer that a request needs.
			name: "when the object is empty, it makes no consumer",
			validateFunc: func() {
				info(&jetstream.ObjectInfo{Bucket: "b", NUID: "n1"}, nil)

				got, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.NoError(err)
				s.Empty(got)
			},
		},
		{
			name: "when the object is a link, the bucket follows it",
			validateFunc: func() {
				info(&jetstream.ObjectInfo{ObjectMeta: jetstream.ObjectMeta{
					Opts: &jetstream.ObjectMetaOptions{
						Link: &jetstream.ObjectLink{Bucket: "b", Name: "p"},
					},
				}}, nil)
				s.store.EXPECT().GetBytes(gomock.Any(), "o").Return([]byte("data"), nil)

				got, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.NoError(err)
				s.Equal([]byte("data"), got)
			},
		},
		{
			name: "when the object is not there returns the error",
			validateFunc: func() {
				info(nil, jetstream.ErrObjectNotFound)

				_, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.ErrorIs(err, jetstream.ErrObjectNotFound)
			},
		},
		{
			name: "when the server makes no consumer returns the error",
			validateFunc: func() {
				info(chunked, nil)
				s.js.EXPECT().
					OrderedConsumer(gomock.Any(), "OBJ_b", gomock.Any()).
					Return(nil, errBoom)

				_, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.ErrorIs(err, errBoom)
			},
		},
		{
			name: "when the connection closes before the first chunk returns the error",
			validateFunc: func() {
				info(chunked, nil)
				consumer := mocks.NewMockConsumer(s.ctrl)
				consumer.EXPECT().Messages(gomock.Any()).Return(nil, nats.ErrConnectionClosed)
				s.js.EXPECT().
					OrderedConsumer(gomock.Any(), "OBJ_b", gomock.Any()).
					Return(consumer, nil)

				_, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.ErrorIs(err, nats.ErrConnectionClosed)
			},
		},
		{
			name: "when the bucket is not there returns the error",
			validateFunc: func() {
				s.js.EXPECT().
					ObjectStore(gomock.Any(), "b").
					Return(nil, jetstream.ErrBucketNotFound)

				_, err := s.client.ObjectGetBytes(s.ctx, "b", "o")
				s.ErrorIs(err, jetstream.ErrBucketNotFound)
				s.ErrorContains(err, "failed to get Object Store bucket b")
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *ObjectStorePublicTestSuite) TestObjectGet() {
	// info makes the bucket return info once.
	info := func(info *jetstream.ObjectInfo, err error) {
		s.open()
		s.store.EXPECT().GetInfo(gomock.Any(), "o").Return(info, err)
	}
	chunked := &jetstream.ObjectInfo{Bucket: "b", NUID: "n1", Size: 5, Chunks: 1}

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "when the object is larger than the window, it streams in parts",
			validateFunc: func() {
				content := bytes.Repeat([]byte("osapi 1.1.0\n"), 5<<20/12)
				nc := s.storeObject(content, nil)
				pulls, err := nc.SubscribeSync("$JS.API.CONSUMER.MSG.NEXT.>")
				s.Require().NoError(err)
				s.Require().NoError(nc.Flush())

				r, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.Require().NoError(err)
				got, err := io.ReadAll(r)
				s.Require().NoError(err)
				s.True(bytes.Equal(content, got))
				s.NoError(r.Error())
				info, err := r.Info()
				s.Require().NoError(err)
				s.Equal(uint64(len(content)), info.Size)
				s.NoError(r.Close())
				// A second close changes nothing.
				s.NoError(r.Close())

				s.Require().NoError(nc.Flush())
				count, _, err := pulls.Pending()
				s.Require().NoError(err)
				s.GreaterOrEqual(count, 5)
			},
		},
		{
			name: "when the content does not have the digest, the end of the read is the mismatch",
			validateFunc: func() {
				s.storeObject(
					[]byte("osapi"),
					func(info *jetstream.ObjectInfo) { info.Digest = "SHA-256=x" },
				)

				r, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.Require().NoError(err)
				defer func() { s.NoError(r.Close()) }()
				_, err = io.ReadAll(r)
				s.ErrorIs(err, jetstream.ErrDigestMismatch)
				s.ErrorIs(r.Error(), jetstream.ErrDigestMismatch)
			},
		},
		{
			name: "when the content is shorter than the size, the end of the read refuses it",
			validateFunc: func() {
				s.storeObject([]byte("osapi"), func(info *jetstream.ObjectInfo) { info.Size++ })

				r, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.Require().NoError(err)
				defer func() { s.NoError(r.Close()) }()
				got, err := io.ReadAll(r)
				s.ErrorIs(err, io.ErrUnexpectedEOF)
				s.ErrorContains(err, "object o has 5 of its 6 bytes")
				s.Equal([]byte("osapi"), got)
				s.ErrorIs(r.Error(), io.ErrUnexpectedEOF)
			},
		},
		{
			name: "when a chunk is not there, it is refused as short at once",
			validateFunc: func() {
				s.storeObject([]byte("osapi"), func(info *jetstream.ObjectInfo) { info.Chunks++ })

				_, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.ErrorIs(err, io.ErrUnexpectedEOF)
				s.ErrorContains(err, "object o has 1 of its 2 chunks")
			},
		},
		{
			name: "when the context ends during the read, the pull stops with its error",
			validateFunc: func() {
				nc := s.storeObject(bytes.Repeat([]byte("osapi"), 4<<20/5), nil)
				before := nc.NumSubscriptions()
				ctx, cancel := context.WithCancel(s.ctx)

				r, err := s.client.ObjectGet(ctx, "b", "o")
				s.Require().NoError(err)
				defer func() { s.NoError(r.Close()) }()
				_, err = io.ReadFull(r, make([]byte, 1))
				s.Require().NoError(err)
				s.Greater(nc.NumSubscriptions(), before)
				cancel()
				// The end of ctx, and not a read or the close, stops the pull.
				s.Eventually(func() bool { return nc.NumSubscriptions() == before },
					time.Second, time.Millisecond)
				_, err = io.ReadAll(r)
				s.ErrorIs(err, context.Canceled)
				s.ErrorContains(err, "read the chunks of object o")
				s.ErrorIs(r.Error(), context.Canceled)
			},
		},
		{
			name: "when the bucket is deleted during the read, the read ends with its context",
			validateFunc: func() {
				nc := s.storeObject(bytes.Repeat([]byte("osapi"), 4<<20/5), nil)
				js, err := jetstream.New(nc)
				s.Require().NoError(err)
				ctx, cancel := context.WithTimeout(s.ctx, time.Second)
				defer cancel()

				r, err := s.client.ObjectGet(ctx, "b", "o")
				s.Require().NoError(err)
				defer func() { s.NoError(r.Close()) }()
				// The open made the consumer. The first read sends the first pull.
				s.Require().NoError(js.DeleteObjectStore(s.ctx, "b"))

				ended := make(chan error, 1)
				go func() {
					_, err := io.ReadAll(r)
					ended <- err
				}()
				select {
				case err := <-ended:
					s.ErrorIs(err, context.DeadlineExceeded)
					s.ErrorContains(err, "read the chunks of object o")
				case <-time.After(10 * time.Second):
					s.Fail("the read did not end")
				}
			},
		},
		{
			name: "when the object is a link, it streams the object of the link",
			validateFunc: func() {
				nc := s.storeObject([]byte("osapi"), nil)
				js, err := jetstream.New(nc)
				s.Require().NoError(err)
				store, err := js.ObjectStore(s.ctx, "b")
				s.Require().NoError(err)
				target, err := store.GetInfo(s.ctx, "o")
				s.Require().NoError(err)
				_, err = store.AddLink(s.ctx, "l", target)
				s.Require().NoError(err)

				r, err := s.client.ObjectGet(s.ctx, "b", "l")
				s.Require().NoError(err)
				defer func() { s.NoError(r.Close()) }()
				got, err := io.ReadAll(r)
				s.Require().NoError(err)
				s.Equal([]byte("osapi"), got)
			},
		},
		{
			// The mock refuses the consumer that a request needs.
			name: "when the object is empty, it reads nothing and makes no consumer",
			validateFunc: func() {
				info(&jetstream.ObjectInfo{Bucket: "b", NUID: "n1"}, nil)

				r, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.Require().NoError(err)
				got, err := io.ReadAll(r)
				s.NoError(err)
				s.Empty(got)
				s.NoError(r.Close())
			},
		},
		{
			name: "when the object is not there returns the error",
			validateFunc: func() {
				info(nil, jetstream.ErrObjectNotFound)

				_, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.ErrorIs(err, jetstream.ErrObjectNotFound)
			},
		},
		{
			name: "when the server makes no consumer returns the error",
			validateFunc: func() {
				info(chunked, nil)
				s.js.EXPECT().
					OrderedConsumer(gomock.Any(), "OBJ_b", gomock.Any()).
					Return(nil, errBoom)

				_, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.ErrorIs(err, errBoom)
				s.ErrorContains(err, "read the chunks of object o")
			},
		},
		{
			name: "when the connection closes before the first chunk returns the error",
			validateFunc: func() {
				info(chunked, nil)
				consumer := mocks.NewMockConsumer(s.ctrl)
				consumer.EXPECT().Messages(gomock.Any()).Return(nil, nats.ErrConnectionClosed)
				s.js.EXPECT().
					OrderedConsumer(gomock.Any(), "OBJ_b", gomock.Any()).
					Return(consumer, nil)

				_, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.ErrorIs(err, nats.ErrConnectionClosed)
			},
		},
		{
			name: "when the client is not connected returns the error",
			validateFunc: func() {
				client.SetJetStream(s.client, nil)

				_, err := s.client.ObjectGet(s.ctx, "b", "o")
				s.ErrorIs(err, client.ErrNotConnected)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *ObjectStorePublicTestSuite) TestObjectInfo() {
	info := &jetstream.ObjectInfo{ObjectMeta: jetstream.ObjectMeta{Name: "o"}}

	setup := func(st *mocks.MockObjectStore, err error) {
		st.EXPECT().GetInfo(gomock.Any(), "o").Return(info, err)
	}
	call := func(c *client.Client) (any, error) { return c.ObjectInfo(s.ctx, "b", "o") }

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the answer of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, nil)

				got, err := call(s.client)
				s.NoError(err)
				s.Equal(info, got)
			},
		},
		{
			name: "returns the error of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, errBoom)

				_, err := call(s.client)
				s.ErrorIs(err, errBoom)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *ObjectStorePublicTestSuite) TestObjectList() {
	info := &jetstream.ObjectInfo{ObjectMeta: jetstream.ObjectMeta{Name: "o"}}

	setup := func(st *mocks.MockObjectStore, err error) {
		st.EXPECT().List(gomock.Any()).Return([]*jetstream.ObjectInfo{info}, err)
	}
	call := func(c *client.Client) (any, error) { return c.ObjectList(s.ctx, "b") }

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the answer of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, nil)

				got, err := call(s.client)
				s.NoError(err)
				s.Equal([]*jetstream.ObjectInfo{info}, got)
			},
		},
		{
			name: "returns the error of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, errBoom)

				_, err := call(s.client)
				s.ErrorIs(err, errBoom)
			},
		},
		{
			name: "of an empty bucket returns an empty list",
			validateFunc: func() {
				s.open()
				s.store.EXPECT().List(gomock.Any()).Return(nil, jetstream.ErrNoObjectsFound)

				got, err := s.client.ObjectList(s.ctx, "b")
				s.NoError(err)
				s.Equal([]*jetstream.ObjectInfo{}, got)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *ObjectStorePublicTestSuite) TestObjectDelete() {
	setup := func(st *mocks.MockObjectStore, err error) {
		st.EXPECT().Delete(gomock.Any(), "o").Return(err)
	}
	call := func(c *client.Client) (any, error) { return nil, c.ObjectDelete(s.ctx, "b", "o") }

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the answer of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, nil)

				got, err := call(s.client)
				s.NoError(err)
				s.Equal(nil, got)
			},
		},
		{
			name: "returns the error of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, errBoom)

				_, err := call(s.client)
				s.ErrorIs(err, errBoom)
			},
		},
		{
			name: "asks the server for the handle once",
			validateFunc: func() {
				s.open()
				s.store.EXPECT().Delete(gomock.Any(), "o").Return(nil).Times(2)

				s.NoError(s.client.ObjectDelete(s.ctx, "b", "o"))
				s.NoError(s.client.ObjectDelete(s.ctx, "b", "o"))
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func (s *ObjectStorePublicTestSuite) TestObjectStoreStatus() {
	setup := func(st *mocks.MockObjectStore, err error) {
		st.EXPECT().Status(gomock.Any()).Return(nil, err)
	}
	call := func(c *client.Client) (any, error) {
		st, err := c.ObjectStoreStatus(s.ctx, "b")
		if st == nil {
			return nil, err
		}

		return st, err
	}

	tests := []struct {
		name         string
		validateFunc func()
	}{
		{
			name: "returns the answer of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, nil)

				got, err := call(s.client)
				s.NoError(err)
				s.Equal(nil, got)
			},
		},
		{
			name: "returns the error of the bucket",
			validateFunc: func() {
				s.open()
				setup(s.store, errBoom)

				_, err := call(s.client)
				s.ErrorIs(err, errBoom)
			},
		},
	}

	for _, tc := range tests {
		s.Run(tc.name, tc.validateFunc)
	}
}

func TestObjectStorePublicTestSuite(t *testing.T) {
	suite.Run(t, new(ObjectStorePublicTestSuite))
}
