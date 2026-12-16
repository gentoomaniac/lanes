package storage_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/storage"
)

func newStore(t *testing.T) (*storage.Filesystem, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.NewFilesystem(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func TestPutOpenDelete(t *testing.T) {
	store, _ := newStore(t)
	stored, err := store.Put(t.Context(), strings.NewReader("hello"), 100, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Size != 5 {
		t.Errorf("size %d, want 5", stored.Size)
	}

	file, err := store.Open(t.Context(), stored.Key)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(file)
	file.Close()
	if string(content) != "hello" || file.Size() != 5 || file.ModTime().IsZero() {
		t.Errorf("got %q, size %d, modtime %v", content, file.Size(), file.ModTime())
	}

	if err := store.Delete(t.Context(), stored.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open(t.Context(), stored.Key); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("open after delete: %v, want ErrNotFound", err)
	}
	if err := store.Delete(t.Context(), stored.Key); err != nil {
		t.Errorf("deleting twice: %v", err)
	}
}

func TestPutSizeLimit(t *testing.T) {
	store, dir := newStore(t)
	if _, err := store.Put(t.Context(), bytes.NewReader(make([]byte, 10)), 10, ""); err != nil {
		t.Errorf("file exactly at the limit: %v", err)
	}
	_, err := store.Put(t.Context(), bytes.NewReader(make([]byte, 11)), 10, "")
	if !errors.Is(err, storage.ErrTooLarge) {
		t.Fatalf("file over the limit: %v, want ErrTooLarge", err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, "tmp", "*"))
	if len(leftovers) != 0 {
		t.Errorf("temp files left behind: %v", leftovers)
	}
}

func TestKeysCannotEscapeTheRoot(t *testing.T) {
	store, dir := newStore(t)
	outside := filepath.Join(filepath.Dir(dir), "outside")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"../outside", "", "../../etc/passwd", "ab/cd", strings.Repeat("g", 32)} {
		if _, err := store.Open(t.Context(), key); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Open(%q): %v, want ErrNotFound", key, err)
		}
		if err := store.Delete(t.Context(), key); err != nil {
			t.Errorf("Delete(%q): %v", key, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("file outside the root was touched: %v", err)
	}
}

func TestListLeavesTheTLSDirectoryAlone(t *testing.T) {
	t.Parallel()
	store, dir := newStore(t)
	key := filepath.Join(dir, storage.TLSDir, "self-signed.key")
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	listed, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range listed {
		if strings.HasPrefix(file.Path, filepath.Join(dir, storage.TLSDir)) {
			t.Errorf("List returns %s, so lanes files --delete would remove it", file.Path)
		}
	}
}
