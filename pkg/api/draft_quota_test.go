package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

func TestDraftsCountAgainstTheQuotaUntilTheyAreSwept(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"storage_limit_mb": 1})
	path := "/api/cards/" + f.cardID + "/attachments"

	draft := id(f.bob.uploadOK(path+"?draft=true", "a.txt", quotaFile()))
	if used, _ := storageOf(f.bob); used != 600<<10 {
		t.Fatalf("usage %v after a draft, want the draft counted", used)
	}
	if status, _ := f.bob.upload(path, "b.txt", quotaFile()); status != http.StatusForbidden {
		t.Errorf("upload next to a draft that fills the quota: %d, want 403", status)
	}

	if _, err := f.e.pool.Exec(t.Context(), `UPDATE attachments SET created_at = now() - interval '2 days' WHERE id = $1`, draft); err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewFilesystem(f.e.filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	// A server's workers sweep once when they start.
	sweeper := httptest.NewServer(api.New(t.Context(), f.e.pool, config.Config{MaxUploadMB: 1}, store))
	t.Cleanup(sweeper.Close)
	deadline := time.Now().Add(10 * time.Second)
	for storedFiles(f.e) != 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if used, _ := storageOf(f.bob); used != 0 {
		t.Errorf("usage %v after the sweep, want 0", used)
	}
	f.bob.uploadOK(path, "c.txt", quotaFile())
}
