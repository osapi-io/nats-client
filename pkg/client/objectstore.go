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
	"io"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/attribute"
)

const (
	// objectChunks is how many chunks of an object ObjectGetBytes asks the
	// server for at a time: 1 MiB, with the default chunk of 128 KiB. A slow
	// link carries that in the 10 seconds that the server waits for a write.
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
// of the object, objectChunks at a time.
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
				return pullObject(ctx, js, store, bucket, name)
			})
		})
}

// pullObject returns the content of the object name of store, which it checks
// against its digest.
//
// The Get of store has the server push the object, with up to 32 MiB in the
// memory of the server for each read. A slow link does not carry that in time,
// so the server drops the connection, and the read starts again.
func pullObject(
	ctx context.Context,
	js jetstream.JetStream,
	store jetstream.ObjectStore,
	bucket string,
	name string,
) ([]byte, error) {
	info, err := store.GetInfo(ctx, name)
	if err != nil {
		return nil, err
	}
	if info.Opts != nil && info.Opts.Link != nil {
		// The Get of store follows a link to its object.
		return store.GetBytes(ctx, name)
	}
	if info.Size == 0 {
		return nil, nil
	}

	consumer, err := js.OrderedConsumer(ctx, "OBJ_"+bucket, jetstream.OrderedConsumerConfig{
		FilterSubjects:    []string{"$O." + bucket + ".C." + info.NUID},
		InactiveThreshold: objectConsumerIdle,
	})
	if err != nil {
		return nil, fmt.Errorf("read the chunks of object %s: %w", name, err)
	}
	chunks, err := consumer.Messages(jetstream.PullMaxMessages(objectChunks))
	if err != nil {
		return nil, fmt.Errorf("read the chunks of object %s: %w", name, err)
	}
	defer chunks.Stop()
	// Next makes the consumer again when its stream does not answer. It tries
	// that without a limit, and only Stop ends it.
	stop := context.AfterFunc(ctx, chunks.Stop)
	defer stop()

	content := make([]byte, 0, min(info.Size, objectPrealloc))
	for range info.Chunks {
		chunk, err := chunks.Next(jetstream.NextContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("read the chunks of object %s: %w", name, cmp.Or(ctx.Err(), err))
		}
		content = append(content, chunk.Data()...)
	}
	sum := sha256.New()
	sum.Write(content)
	if jetstream.GetObjectDigestValue(sum) != info.Digest {
		return nil, jetstream.ErrDigestMismatch
	}

	return content, nil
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
