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
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	// objectChunks is how many chunks of an object ObjectGetBytes and
	// ObjectGet ask the server for at a time: 1 MiB, with the default chunk
	// of 128 KiB. A slow link carries that in the 10 seconds that the server
	// waits for a write.
	objectChunks = 8
	// objectConsumerIdle is how long the server keeps the consumer of a read
	// that ended.
	objectConsumerIdle = 30 * time.Second
	// objectPrealloc is the most memory that the size of an object reserves
	// before its content comes, so a size that is not possible does not panic.
	objectPrealloc = 128 << 20
)

// objectAttr is the attribute of the name of an object, on its span only.
func objectAttr(
	name string,
) attribute.KeyValue {
	return attribute.String("nats.object.name", name)
}

// ObjectStoreCreateOrUpdate creates the Object Store bucket of config, or
// updates it to match. As with KVCreateOrUpdate, a bucket whose storage type
// differs stays as it is.
func (c *Client) ObjectStoreCreateOrUpdate(
	ctx context.Context,
	config jetstream.ObjectStoreConfig,
) error {
	return observeErr(ctx, c.tel, newOp("objectstore.create_or_update", config.Bucket),
		func(ctx context.Context) error {
			c.logger.Debug(
				"creating/updating Object Store bucket",
				slog.String("bucket", config.Bucket),
			)

			js, err := c.JetStream()
			if err != nil {
				return err
			}
			store, err := js.CreateOrUpdateObjectStore(ctx, config)
			if err != nil && isStorageTypeError(err) {
				c.logger.Debug(
					"Object Store exists with different storage type, keeping it",
					slog.String("bucket", config.Bucket),
				)
				store, err = js.ObjectStore(ctx, config.Bucket)
			}
			if err != nil {
				return fmt.Errorf(
					"failed to create/update Object Store bucket %s: %w",
					config.Bucket,
					err,
				)
			}
			c.remember(&c.objectStores, js, config.Bucket, store)

			return nil
		})
}

// objectStore returns the handle of bucket, from the server the first time.
func (c *Client) objectStore(
	ctx context.Context,
	bucket string,
) (jetstream.ObjectStore, error) {
	if store, ok := c.objectStores.Load(bucket); ok {
		return store.(jetstream.ObjectStore), nil
	}
	js, err := c.JetStream()
	if err != nil {
		return nil, err
	}
	store, err := js.ObjectStore(ctx, bucket)
	if err != nil {
		return nil, fmt.Errorf("failed to get Object Store bucket %s: %w", bucket, err)
	}
	c.remember(&c.objectStores, js, bucket, store)

	return store, nil
}

// onObjectStore runs fn on the handle of bucket.
func onObjectStore[T any](
	ctx context.Context,
	c *Client,
	bucket string,
	fn func(jetstream.ObjectStore) (T, error),
) (T, error) {
	store, err := c.objectStore(ctx, bucket)
	if err != nil {
		var zero T
		return zero, err
	}
	v, err := fn(store)

	return v, forget(&c.objectStores, bucket, err)
}

// ObjectPut writes the object of meta, read from reader, to bucket.
func (c *Client) ObjectPut(
	ctx context.Context,
	bucket string,
	meta jetstream.ObjectMeta,
	reader io.Reader,
) (*jetstream.ObjectInfo, error) {
	return observe(ctx, c.tel, newOp("objectstore.put", bucket, objectAttr(meta.Name)),
		func(ctx context.Context) (*jetstream.ObjectInfo, error) {
			return onObjectStore(ctx, c, bucket,
				func(store jetstream.ObjectStore) (*jetstream.ObjectInfo, error) {
					return store.Put(ctx, meta, reader)
				})
		})
}

// ObjectPutBytes writes data as the object name to bucket.
func (c *Client) ObjectPutBytes(
	ctx context.Context,
	bucket string,
	name string,
	data []byte,
) (*jetstream.ObjectInfo, error) {
	return observe(ctx, c.tel, newOp("objectstore.put", bucket, objectAttr(name)),
		func(ctx context.Context) (*jetstream.ObjectInfo, error) {
			return onObjectStore(ctx, c, bucket,
				func(store jetstream.ObjectStore) (*jetstream.ObjectInfo, error) {
					return store.PutBytes(ctx, name, data)
				})
		})
}

// ObjectGetBytes returns the content of the object name in bucket. An object
// that is not there returns jetstream.ErrObjectNotFound. It pulls the chunks
// of the object, objectChunks at a time, and refuses the content as
// ObjectGet does.
func (c *Client) ObjectGetBytes(
	ctx context.Context,
	bucket string,
	name string,
) ([]byte, error) {
	return observe(ctx, c.tel, newOp("objectstore.get", bucket, objectAttr(name)),
		func(ctx context.Context) ([]byte, error) {
			js, err := c.JetStream()
			if err != nil {
				return nil, err
			}

			return onObjectStore(ctx, c, bucket, func(store jetstream.ObjectStore) ([]byte, error) {
				info, err := store.GetInfo(ctx, name)
				if err != nil {
					return nil, err
				}
				if isLink(info) {
					// The Get of store follows a link to its object.
					return store.GetBytes(ctx, name)
				}
				r, err := pullObject(ctx, js, bucket, name, info)
				if err != nil {
					return nil, err
				}
				//nolint:errcheck // the close of a pull only stops it
				defer func() { _ = r.Close() }()

				content := make([]byte, 0, min(info.Size, objectPrealloc))
				for {
					chunk, err := r.chunk()
					if errors.Is(err, io.EOF) {
						return content, nil
					}
					if err != nil {
						return nil, err
					}
					content = append(content, chunk...)
				}
			})
		})
}

// ObjectGet streams the content of the object name in bucket. It pulls the
// chunks of the object, objectChunks at a time, as ObjectGetBytes does, and
// keeps at most the chunks of one pull in memory. In place of io.EOF, the
// reader gives an error that wraps io.ErrUnexpectedEOF when the content is
// shorter than the size of the object, and jetstream.ErrDigestMismatch when
// the content does not have the digest of the object. An object that has
// fewer chunks than its information returns io.ErrUnexpectedEOF at once, and
// an object that is not there returns jetstream.ErrObjectNotFound. The reads
// use ctx: when ctx ends, the pull stops, and the reader gives the error of
// ctx after the rest of the chunk that it has. Thus ctx lasts until the
// caller closes the reader. The span and the metric of the call end at the
// close, with the error of the read.
func (c *Client) ObjectGet(
	ctx context.Context,
	bucket string,
	name string,
) (jetstream.ObjectResult, error) {
	o := newOp("objectstore.get", bucket, objectAttr(name))
	began := time.Now()
	ctx, span := c.tel.start(ctx, o, trace.SpanKindClient)
	r, err := c.openObject(ctx, bucket, name)
	if err != nil {
		c.tel.end(ctx, o, span, began, err)

		return nil, err
	}

	return &observedObject{
		ObjectResult: r,
		end:          func(err error) { c.tel.end(ctx, o, span, began, err) },
	}, nil
}

// openObject is the stream of the object name in bucket.
func (c *Client) openObject(
	ctx context.Context,
	bucket string,
	name string,
) (jetstream.ObjectResult, error) {
	js, err := c.JetStream()
	if err != nil {
		return nil, err
	}

	return onObjectStore(ctx, c, bucket,
		func(store jetstream.ObjectStore) (jetstream.ObjectResult, error) {
			info, err := store.GetInfo(ctx, name)
			if err != nil {
				return nil, err
			}
			if isLink(info) {
				// The Get of store follows a link to its object.
				return store.Get(ctx, name)
			}

			return pullObject(ctx, js, bucket, name, info)
		})
}

// isLink reports whether the object of info is a link to another object.
func isLink(
	info *jetstream.ObjectInfo,
) bool {
	return info.Opts != nil && info.Opts.Link != nil
}

// objectReader is the content of the object name, which it pulls in chunks
// and checks against the digest of the object at the end.
//
// The Get of a bucket has the server push the object, with up to 32 MiB in
// the memory of the server for each read. A slow link does not carry that in
// time, so the server drops the connection, and the read starts again.
type objectReader struct {
	ctx    context.Context
	name   string
	info   *jetstream.ObjectInfo
	chunks jetstream.MessagesContext
	stop   func() bool
	// left is the number of chunks to read.
	left uint32
	// read is the number of bytes in the chunks that came.
	read uint64
	sum  hash.Hash
	// buf is the part of the last chunk that Read did not give.
	buf []byte
	// err ends the read: io.EOF after the last chunk.
	err error
}

// pullObject is the reader of the object name of info in bucket. An empty
// object makes no consumer.
func pullObject(
	ctx context.Context,
	js jetstream.JetStream,
	bucket string,
	name string,
	info *jetstream.ObjectInfo,
) (*objectReader, error) {
	r := &objectReader{ctx: ctx, name: name, info: info, left: info.Chunks, sum: sha256.New()}
	if info.Size == 0 {
		r.err = io.EOF

		return r, nil
	}

	consumer, err := js.OrderedConsumer(ctx, "OBJ_"+bucket, jetstream.OrderedConsumerConfig{
		FilterSubjects:    []string{"$O." + bucket + ".C." + info.NUID},
		InactiveThreshold: objectConsumerIdle,
	})
	if err != nil {
		return nil, fmt.Errorf("read the chunks of object %s: %w", name, err)
	}
	r.chunks, err = consumer.Messages(jetstream.PullMaxMessages(objectChunks))
	if err != nil {
		return nil, fmt.Errorf("read the chunks of object %s: %w", name, err)
	}
	// The new consumer counts the chunks in the stream. A chunk that is not
	// there never comes, so a short object fails now and not at ctx.
	if have := consumer.CachedInfo().NumPending; have < uint64(info.Chunks) {
		r.chunks.Stop()

		return nil, fmt.Errorf("object %s has %d of its %d chunks: %w",
			name, have, info.Chunks, io.ErrUnexpectedEOF)
	}
	// Next makes the consumer again when its stream does not answer. It tries
	// that without a limit, and only Stop ends it.
	r.stop = context.AfterFunc(ctx, r.chunks.Stop)

	return r, nil
}

// chunk is the content of the next chunk, or the error that ends the read:
// io.EOF after the last chunk, io.ErrUnexpectedEOF when the content is
// shorter than the size of the object, jetstream.ErrDigestMismatch when it
// does not have the digest of the object, or the error of ctx.
func (r *objectReader) chunk() ([]byte, error) {
	if r.err != nil {
		return nil, r.err
	}
	if r.left == 0 {
		r.err = io.EOF
		switch {
		case r.read < r.info.Size:
			r.err = fmt.Errorf("object %s has %d of its %d bytes: %w",
				r.name, r.read, r.info.Size, io.ErrUnexpectedEOF)
		case jetstream.GetObjectDigestValue(r.sum) != r.info.Digest:
			r.err = jetstream.ErrDigestMismatch
		}

		return nil, r.err
	}
	msg, err := r.chunks.Next(jetstream.NextContext(r.ctx))
	// Next can give a chunk that came before ctx ended. The read ends anyway.
	if err = cmp.Or(r.ctx.Err(), err); err != nil {
		r.err = fmt.Errorf("read the chunks of object %s: %w", r.name, err)

		return nil, r.err
	}
	r.left--
	r.read += uint64(len(msg.Data()))
	r.sum.Write(msg.Data())

	return msg.Data(), nil
}

// Read reads the content of the object.
func (r *objectReader) Read(
	p []byte,
) (int, error) {
	for len(r.buf) == 0 {
		chunk, err := r.chunk()
		if err != nil {
			return 0, err
		}
		r.buf = chunk
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]

	return n, nil
}

// Close stops the pull of the chunks.
func (r *objectReader) Close() error {
	if r.chunks != nil {
		r.stop()
		r.chunks.Stop()
	}

	return nil
}

// Info is the information of the object.
func (r *objectReader) Info() (*jetstream.ObjectInfo, error) {
	return r.info, nil
}

// Error is the error that ended the read, or nil before it ends and at
// io.EOF.
func (r *objectReader) Error() error {
	if errors.Is(r.err, io.EOF) {
		return nil
	}

	return r.err
}

// observedObject is the stream of ObjectGet. Its close ends the span and the
// metric of the call, with the first error of a read, or else the error of
// the close.
type observedObject struct {
	jetstream.ObjectResult
	err error
	end func(err error)
}

// Read reads the content of the object, and keeps its first error but
// io.EOF for the end of the call.
func (o *observedObject) Read(
	p []byte,
) (int, error) {
	n, err := o.ObjectResult.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && o.err == nil {
		o.err = err
	}

	return n, err
}

// Close closes the stream, and ends the call the first time.
func (o *observedObject) Close() error {
	err := o.ObjectResult.Close()
	if o.end != nil {
		o.end(cmp.Or(o.err, err))
		o.end = nil
	}

	return err
}

// ObjectInfo returns the information of the object name in bucket, such as
// its size and its digest, without its content.
func (c *Client) ObjectInfo(
	ctx context.Context,
	bucket string,
	name string,
) (*jetstream.ObjectInfo, error) {
	return observe(ctx, c.tel, newOp("objectstore.info", bucket, objectAttr(name)),
		func(ctx context.Context) (*jetstream.ObjectInfo, error) {
			return onObjectStore(ctx, c, bucket,
				func(store jetstream.ObjectStore) (*jetstream.ObjectInfo, error) {
					return store.GetInfo(ctx, name)
				})
		})
}

// ObjectList returns the information of each object in bucket. A bucket with
// no object returns an empty list, not an error.
func (c *Client) ObjectList(
	ctx context.Context,
	bucket string,
) ([]*jetstream.ObjectInfo, error) {
	return observe(ctx, c.tel, newOp("objectstore.list", bucket),
		func(ctx context.Context) ([]*jetstream.ObjectInfo, error) {
			return onObjectStore(ctx, c, bucket,
				func(store jetstream.ObjectStore) ([]*jetstream.ObjectInfo, error) {
					infos, err := store.List(ctx)
					if errors.Is(err, jetstream.ErrNoObjectsFound) {
						return []*jetstream.ObjectInfo{}, nil
					}

					return infos, err
				})
		})
}

// ObjectDelete deletes the object name from bucket.
func (c *Client) ObjectDelete(
	ctx context.Context,
	bucket string,
	name string,
) error {
	return observeErr(ctx, c.tel, newOp("objectstore.delete", bucket, objectAttr(name)),
		func(ctx context.Context) error {
			_, err := onObjectStore(
				ctx,
				c,
				bucket,
				func(store jetstream.ObjectStore) (struct{}, error) {
					return struct{}{}, store.Delete(ctx, name)
				},
			)

			return err
		})
}

// ObjectStoreStatus returns the status of bucket, such as its size.
func (c *Client) ObjectStoreStatus(
	ctx context.Context,
	bucket string,
) (jetstream.ObjectStoreStatus, error) {
	return observe(ctx, c.tel, newOp("objectstore.status", bucket),
		func(ctx context.Context) (jetstream.ObjectStoreStatus, error) {
			return onObjectStore(ctx, c, bucket,
				func(store jetstream.ObjectStore) (jetstream.ObjectStoreStatus, error) {
					return store.Status(ctx)
				})
		})
}
