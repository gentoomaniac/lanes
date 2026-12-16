package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/storage"
	"github.com/gentoomaniac/lanes/pkg/tlscert"
)

func TestFilesListsAndDeletesOrphans(t *testing.T) {
	pool := dbtest.New(t)
	dir := t.TempDir()
	store, err := storage.NewFilesystem(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	write := func(path string) string {
		t.Helper()
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const (
		keptKey    = "aa00000000000000000000000000000a"
		orphanKey  = "bb00000000000000000000000000000b"
		missingKey = "cc00000000000000000000000000000c"
	)
	kept := write("aa/" + keptKey)
	orphan := write("bb/" + orphanKey)
	leftover := write("tmp/upload-123")

	// link_previews has no foreign keys, so it is the cheapest table that refers to files.
	_, err = pool.Exec(t.Context(),
		`INSERT INTO link_previews (board_id, url, expires_at, image_key, favicon_key)
		 VALUES ($1, 'https://example.com', now(), $2, $3)`, "11111111-1111-1111-1111-111111111111", keptKey, missingKey)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runFiles(t.Context(), &out, pool, store, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{orphan, leftover, "link preview icon", missingKey, "2 orphan files", "1 rows refer to a missing file", "nothing deleted"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("dry run output lacks %q:\n%s", want, &out)
		}
	}
	if strings.Contains(out.String(), kept) {
		t.Errorf("a referenced file is reported as an orphan:\n%s", &out)
	}
	for _, path := range []string{kept, orphan, leftover} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the dry run removed %s", path)
		}
	}

	out.Reset()
	if err := runFiles(t.Context(), &out, pool, store, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("--delete removed a referenced file: %v", err)
	}
	for _, path := range []string{orphan, leftover} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("--delete left %s (err %v)", path, err)
		}
	}
	if !strings.Contains(out.String(), "freed 8 bytes") {
		t.Errorf("output does not report the freed bytes:\n%s", &out)
	}
}

// The TLS key lives in the attachments directory; deleting orphans must never take it.
func TestFilesDeleteKeepsTheTLSCertificate(t *testing.T) {
	pool := dbtest.New(t)
	dir := t.TempDir()
	store, err := storage.NewFilesystem(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tlscert.Load(filepath.Join(dir, storage.TLSDir), []string{"localhost"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runFiles(t.Context(), &out, pool, store, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), storage.TLSDir) {
		t.Errorf("the TLS files are reported:\n%s", &out)
	}
	files, err := filepath.Glob(filepath.Join(dir, storage.TLSDir, "*"))
	if err != nil || len(files) != 2 {
		t.Errorf("TLS files after --delete: %v (%v)", files, err)
	}
}
