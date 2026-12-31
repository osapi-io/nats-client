# Object store

These methods create Object Store buckets, and write, read and delete the
objects in them. A bucket keeps large blobs. NATS divides each blob into chunks.
Each method takes the name of the bucket. The client keeps a handle for each
bucket, as it does for a KV bucket.

## Methods

| Method                                    | Description                                                        |
| ----------------------------------------- | ------------------------------------------------------------------ |
| `ObjectStoreCreateOrUpdate(ctx, config)`  | Create a bucket, or change it to agree with the configuration      |
| `ObjectPut(ctx, bucket, meta, reader)`    | Write the object of `meta` from a reader                           |
| `ObjectPutBytes(ctx, bucket, name, data)` | Write bytes as an object                                           |
| `ObjectGetBytes(ctx, bucket, name)`       | Read the content of an object                                      |
| `ObjectGet(ctx, bucket, name)`            | Stream the content of an object, and give its information          |
| `ObjectInfo(ctx, bucket, name)`           | Read the information of an object, for example its size and digest |
| `ObjectList(ctx, bucket)`                 | Return the information of each object                              |
| `ObjectDelete(ctx, bucket, name)`         | Delete an object                                                   |
| `ObjectStoreStatus(ctx, bucket)`          | Return the status of the bucket, for example its size              |

## Usage

```go
err := c.ObjectStoreCreateOrUpdate(ctx, jetstream.ObjectStoreConfig{
    Bucket:   "file-objects",
    MaxBytes: 500 * 1024 * 1024,
    Storage:  jetstream.FileStorage,
})

info, err := c.ObjectPutBytes(ctx, "file-objects", "nginx.conf", content)
data, err := c.ObjectGetBytes(ctx, "file-objects", "nginx.conf")

r, err := c.ObjectGet(ctx, "file-objects", "firmware.bin")
defer r.Close()
_, err = io.Copy(dst, r)
err = c.ObjectDelete(ctx, "file-objects", "nginx.conf")
```

## Behavior to know

- An object that is not there makes `ObjectGetBytes`, `ObjectGet` and
  `ObjectInfo` return `jetstream.ErrObjectNotFound`.
- `ObjectGetBytes` and `ObjectGet` ask the server for 8 chunks at a time, which
  is 1 MiB with the default chunk size. Thus a slow link does not make the
  server keep a large part of the object in its memory. Give `ctx` a deadline. A
  read that gets no chunk ends with the error of `ctx`. If the bucket or
  JetStream goes during the read, the read ends 20 seconds or less after `ctx`.
- `ObjectGetBytes` and `ObjectGet` refuse an object that has fewer chunks than
  its information, with an error that wraps `io.ErrUnexpectedEOF`. They do this
  before the first chunk, and do not wait for `ctx`.
- `ObjectGet` keeps at most the chunks of one pull in memory, not the whole
  object. Its reader uses `ctx`, so keep `ctx` until you close the reader. When
  `ctx` ends, the pull stops, and the reader gives the error of `ctx` after the
  rest of its chunk. At the end of the content, the reader gives an error in
  place of `io.EOF` when the content is not correct. The error wraps
  `io.ErrUnexpectedEOF` when the content is shorter than the size of the object.
  It is `jetstream.ErrDigestMismatch` when the content does not have the digest
  of the object. Read to `io.EOF` before you use the content. `ObjectGetBytes`
  returns the same errors.
- The span and the metric of `ObjectGet` end when you close the reader. They
  have the first error of a read.
- A bucket with no objects makes `ObjectList` return an empty list, not an
  error. This agrees with `KVKeys`.
- A bucket with a different storage type stays as it is, as with
  `KVCreateOrUpdate`.
