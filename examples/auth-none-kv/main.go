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

// Package main is an example that connects to NATS with no authentication, and
// creates or updates a KV bucket.
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/osapi-io/nats-client/pkg/client"
)

const kvBucketName = "responses"

func main() {
	logger := slog.Default()

	opts := &client.Options{
		URLs: []string{"nats://localhost:4222"},
		Auth: client.AuthOptions{
			AuthType: client.NoAuth,
		},
	}

	c := client.New(logger, opts)

	if err := c.Connect(context.Background()); err != nil {
		logger.Error("failed to connect", "error", err)
		os.Exit(1)
	}
	defer c.Close()
	logger.Info("connected", "url", c.Connection().URL)

	ctx := context.Background()

	if err := c.KVCreateOrUpdate(ctx, jetstream.KeyValueConfig{Bucket: kvBucketName}); err != nil {
		logger.Error("failed to create KV store", "error", err)
		os.Exit(1)
	}

	logger.Info("kv bucket created", "bucket", kvBucketName)
}
