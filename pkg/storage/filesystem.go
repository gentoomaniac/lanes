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
	"syscall"
	"time"
)

const (
	keyBytes = 16
	// tempDir collects uploads in progress. It lives under the root so that the final rename
	// stays on one filesystem.
	tempDir = "tmp"
	// TLSDir holds the server's own TLS certificate and private key. It is not a stored file, so
	// List leaves it out and `lanes files --delete` can never take it for an orphan.
	TLSDir = "tls"
)

// keyPattern is what Filesystem generates; anything else is refused before it touches a path.
var keyPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Filesystem stores files below a root directory as <root>/<first two key characters>/<key>.
type Filesystem struct {
	root string
	// minFreeBytes is the free space on the filesystem that Put leaves alone; 0 turns the check off.
	minFreeBytes uint64
	// freeBytes reports the free space of the filesystem of a directory; tests replace it.
	freeBytes func(dir string) (uint64, error)
}

// NewFilesystem returns a store rooted at dir, creating it if needed. Put refuses files that
// would leave less than minFreeBytes of free space on the filesystem (0 disables the check).
func NewFilesystem(dir string, minFreeBytes uint64) (*Filesystem, error) {
	if err := os.MkdirAll(filepath.Join(dir, tempDir), 0o750); err != nil {
		return nil, fmt.Errorf("create storage directory: %w", err)
	}
	return &Filesystem{root: dir, minFreeBytes: minFreeBytes, freeBytes: freeDiskBytes}, nil
}

// freeDiskBytes is the space an unprivileged process can still use on the filesystem of dir.
func freeDiskBytes(dir string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Frsize), nil
}

// checkFreeSpace fails with ErrInsufficientStorage when less than the minimum is free.
func (f *Filesystem) checkFreeSpace() error {
	if f.minFreeBytes == 0 {
		return nil
	}
	free, err := f.freeBytes(f.root)
	if err != nil {
		return err
	}
	if free < f.minFreeBytes {
		return ErrInsufficientStorage
	}
	return nil
}

func (f *Filesystem) path(key string) (string, error) {
	if !keyPattern.MatchString(key) {
		return "", ErrNotFound
	}
	return filepath.Join(f.root, key[:2], key), nil
}

func (f *Filesystem) Put(ctx context.Context, data io.Reader, maxBytes int64, _ string) (Stored, error) {
	// The size is unknown up front, so check before writing (cheap refusal of a full disk) and
	// again after (this very file may have used up the margin).
	if err := f.checkFreeSpace(); err != nil {
		return Stored{}, err
	}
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
	if err := f.checkFreeSpace(); err != nil {
		return Stored{}, err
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

// Listed is a file found below the root.
type Listed struct {
	// Path is the file's location on disk.
	Path string
	// Key is the store key of the file, empty for a file that is not stored under the layout
	// Put uses (leftover uploads in the temp directory, foreign files).
	Key  string
	Size int64
}

// List returns every file below the root, for tools that compare the store with the database.
func (f *Filesystem) List() ([]Listed, error) {
	var files []Listed
	err := filepath.WalkDir(f.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && path == filepath.Join(f.root, TLSDir) {
			return filepath.SkipDir
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		listed := Listed{Path: path, Size: info.Size()}
		if key := entry.Name(); keyPattern.MatchString(key) && filepath.Dir(path) == filepath.Join(f.root, key[:2]) {
			listed.Key = key
		}
		files = append(files, listed)
		return nil
	})
	return files, err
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
