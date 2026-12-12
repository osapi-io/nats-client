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

// Package main is an example that connects to NATS with a user and a password,
// and creates or updates a stream.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/osapi-io/nats-client/pkg/client"
)

func main() {
	logger := slog.Default()

	opts := &client.Options{
		URLs: []string{"nats://localhost:4222"},
		Auth: client.AuthOptions{
			AuthType: client.UserPassAuth,
			Username: "myuser",
			Password: "mypassword",
		},
	}

	c := client.New(logger, opts)

	if err := c.Connect(context.Background()); err != nil {
		logger.Error("failed to connect", "error", err)
		os.Exit(1)
	}
	defer c.Close()
	logger.Info("connected", "url", c.Connection().URL)

	streamConfig := jetstream.StreamConfig{
		Name:     "STREAM2",
		Subjects: []string{"stream2.*"},
		Storage:  jetstream.FileStorage,
		Replicas: 1,
	}

	consumerConfigs := []jetstream.ConsumerConfig{
		{
			Durable:    "consumer3",
			AckPolicy:  jetstream.AckExplicitPolicy,
			MaxDeliver: 5,
			AckWait:    30 * time.Second,
		},
		{
			Durable:    "consumer4",
			AckPolicy:  jetstream.AckExplicitPolicy,
			MaxDeliver: 5,
			AckWait:    30 * time.Second,
		},
	}

	ctx := context.Background()

	if err := c.StreamCreateOrUpdate(ctx, streamConfig); err != nil {
		logger.Error("failed setting up jetstream", "error", err)
		os.Exit(1)
	}

	for _, consumerConfig := range consumerConfigs {
		if err := c.ConsumerCreateOrUpdate(ctx, streamConfig.Name, consumerConfig); err != nil {
			logger.Error("failed setting up consumer", "error", err)
			os.Exit(1)
		}
	}
}
