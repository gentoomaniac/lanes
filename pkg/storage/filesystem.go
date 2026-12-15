package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	keyBytes = 16
	// tempDir collects uploads in progress. It lives under the root so that the final rename
	// stays on one filesystem.
	tempDir = "tmp"
)

// keyPattern is what Filesystem generates; anything else is refused before it touches a path.
var keyPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Filesystem stores files below a root directory as <root>/<first two key characters>/<key>.
type Filesystem struct {
	root string
}

// NewFilesystem returns a store rooted at dir, creating it if needed.
func NewFilesystem(dir string) (*Filesystem, error) {
	if err := os.MkdirAll(filepath.Join(dir, tempDir), 0o750); err != nil {
		return nil, fmt.Errorf("create storage directory: %w", err)
	}
	return &Filesystem{root: dir}, nil
}

func (f *Filesystem) path(key string) (string, error) {
	if !keyPattern.MatchString(key) {
		return "", ErrNotFound
	}
	return filepath.Join(f.root, key[:2], key), nil
}

func (f *Filesystem) Put(ctx context.Context, data io.Reader, maxBytes int64, _ string) (Stored, error) {
	tmp, err := os.CreateTemp(filepath.Join(f.root, tempDir), "upload-*")
	if err != nil {
		return Stored{}, err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after the rename; best effort otherwise
	defer tmp.Close()           //nolint:errcheck // closed explicitly below on the success path

	// Reading one byte more than allowed tells "exactly at the limit" from "over it".
	size, err := io.Copy(tmp, io.LimitReader(&contextReader{ctx, data}, maxBytes+1))
	if err != nil {
		return Stored{}, err
	}
	if size > maxBytes {
		return Stored{}, ErrTooLarge
	}

	raw := make([]byte, keyBytes)
	if _, err := rand.Read(raw); err != nil {
		return Stored{}, err
	}
	key := hex.EncodeToString(raw)
	final, _ := f.path(key)
	if err := os.MkdirAll(filepath.Dir(final), 0o750); err != nil {
		return Stored{}, err
	}
	// Readers must never see a half-written file, hence the sync and rename.
	if err := tmp.Sync(); err != nil {
		return Stored{}, err
	}
	if err := tmp.Close(); err != nil {
		return Stored{}, err
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return Stored{}, err
	}
	return Stored{Key: key, Size: size}, nil
}

func (f *Filesystem) Open(_ context.Context, key string) (File, error) {
	path, err := f.path(key)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close() //nolint:errcheck // already failing
		return nil, err
	}
	return &osFile{File: file, info: info}, nil
}

func (f *Filesystem) Delete(_ context.Context, key string) error {
	path, err := f.path(key)
	if err != nil {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

type osFile struct {
	*os.File
	info fs.FileInfo
}

func (o *osFile) Size() int64        { return o.info.Size() }
func (o *osFile) ModTime() time.Time { return o.info.ModTime() }

// contextReader stops a copy when the request is cancelled.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
