// Package storage keeps the files of tasks: on the local disk, or in S3 or
// an S3-compatible service.
package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrNotFound reports a key that the storage does not have.
var ErrNotFound = errors.New("file not found")

// Storage keeps files by key. A key is a relative path with "/" separators.
type Storage interface {
	// Put stores the content under the key. size is -1 when it is unknown.
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	// Open returns the content of the key.
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	// URL returns a link that serves the file directly for a limited time,
	// with the given file name and content type. A storage that cannot
	// make such a link returns "": the server then streams the file.
	URL(ctx context.Context, key, name, contentType string, ttl time.Duration) (string, error)
	Delete(ctx context.Context, key string) error
	// Describe names the storage for a log line.
	Describe() string
}
