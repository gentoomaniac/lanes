// Package storage keeps the bytes of uploaded files. The database holds everything else about
// an attachment; it only keeps the key a Store returned. The filesystem backend is the only one
// so far; another backend (S3, say) implements Store and is picked in the server setup.
package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

var (
	// ErrTooLarge is returned by Put when the data is longer than the limit.
	ErrTooLarge = errors.New("file too large")
	// ErrNotFound is returned by Open for a key that holds nothing.
	ErrNotFound = errors.New("file not found")
	// ErrInsufficientStorage is returned by Put when storing the data would leave less free disk
	// space than the configured minimum.
	ErrInsufficientStorage = errors.New("not enough free disk space for uploads")
)

// Store saves and serves file contents under keys it chooses itself, so callers never build
// storage paths from user input.
type Store interface {
	// Put reads data until EOF and stores it, failing with ErrTooLarge as soon as more than
	// maxBytes arrive. Nothing is stored on failure. contentType is for backends that record it.
	Put(ctx context.Context, data io.Reader, maxBytes int64, contentType string) (Stored, error)
	// Open returns the file for reading, or ErrNotFound.
	Open(ctx context.Context, key string) (File, error)
	// Delete removes the file; a missing file is not an error.
	Delete(ctx context.Context, key string) error
}

// Stored describes a file that Put saved.
type Stored struct {
	Key  string
	Size int64
}

// File is an open stored file. It is an io.ReadSeeker so that http.ServeContent can serve ranges.
type File interface {
	io.ReadSeekCloser
	Size() int64
	ModTime() time.Time
}
