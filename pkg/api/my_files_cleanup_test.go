package api_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestCleanUpDeletesOnlyTheCallersOldFiles(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	cardPath := "/api/cards/" + f.cardID
	old := f.bob.uploadOK(cardPath+"/attachments", "old.txt", []byte("12345"))
	oldDraft := f.bob.uploadOK(cardPath+"/attachments?draft=true", "old-draft.txt", []byte("123"))
	f.bob.uploadOK(cardPath+"/attachments", "new.txt", []byte("1234567"))
	owners := f.owner.uploadOK(cardPath+"/attachments", "owners-old.txt", []byte("123456789"))
	for _, file := range []obj{old, oldDraft, owners} {
		if _, err := f.e.pool.Exec(t.Context(), `UPDATE attachments SET created_at = now() - interval '60 days' WHERE id = $1`, id(file)); err != nil {
			t.Fatal(err)
		}
	}
	before := url.QueryEscape(time.Now().AddDate(0, 0, -30).Format(time.RFC3339))

	preview := f.bob.expect(http.StatusOK, "GET", "/api/me/files/cleanup?before="+before, nil)
	if preview["count"] != float64(2) || preview["bytes"] != float64(8) {
		t.Errorf("preview %v, want 2 files of 8 bytes", preview)
	}
	if used, _ := storageOf(f.bob); used != 15 {
		t.Errorf("the preview changed the usage to %v", used)
	}

	done := f.bob.expect(http.StatusOK, "POST", "/api/me/files/cleanup?before="+before, nil)
	if done["count"] != float64(2) || done["bytes"] != float64(8) {
		t.Errorf("cleanup %v, want 2 files of 8 bytes", done)
	}
	page := myFiles(f.bob, "")
	if items := objsOf(t, page, "items"); len(items) != 1 || items[0]["filename"] != "new.txt" {
		t.Errorf("left after the cleanup: %v", items)
	}
	if page["storage_used_bytes"] != float64(7) {
		t.Errorf("usage %v, want only the new file's 7 bytes", page["storage_used_bytes"])
	}
	// The old card file stays as a placeholder, the draft is gone; the owner's file was never touched.
	files := objsOf(t, f.owner.expect(http.StatusOK, "GET", cardPath, nil), "attachments")
	deleted := map[string]bool{}
	for _, file := range files {
		deleted[file["filename"].(string)] = file["is_deleted"] == true
	}
	if len(deleted) != 3 || !deleted["old.txt"] || deleted["new.txt"] || deleted["owners-old.txt"] {
		t.Errorf("attachments %v", deleted)
	}
	if got := storedFiles(f.e); got != 2 {
		t.Errorf("%d files stored, want the new file and the owner's", got)
	}

	if again := f.bob.expect(http.StatusOK, "POST", "/api/me/files/cleanup?before="+before, nil); again["count"] != float64(0) {
		t.Errorf("a second cleanup deleted %v", again)
	}
}

func TestCleanUpSkipsWhatTheUserMayNotDelete(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	file := f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", "old.txt", []byte("12345"))
	if _, err := f.e.pool.Exec(t.Context(), `UPDATE attachments SET created_at = now() - interval '60 days' WHERE id = $1`, id(file)); err != nil {
		t.Fatal(err)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID+"/members/"+f.bob.id, obj{"role": "viewer"})
	before := url.QueryEscape(time.Now().Format(time.RFC3339))

	if got := f.bob.expect(http.StatusOK, "POST", "/api/me/files/cleanup?before="+before, nil); got["count"] != float64(0) {
		t.Errorf("an observer cleaned up %v", got)
	}
	if used, _ := storageOf(f.bob); used != 5 {
		t.Errorf("usage %v, want the file to stay", used)
	}
	f.bob.expectStatus(http.StatusBadRequest, "POST", "/api/me/files/cleanup", nil)
	f.bob.expectStatus(http.StatusBadRequest, "GET", "/api/me/files/cleanup?before=yesterday", nil)
	f.e.newClient().expectStatus(http.StatusUnauthorized, "POST", "/api/me/files/cleanup?before="+before, nil)
}

func TestCleanUpRunsInBatchesAndTellsWhatRemains(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	_, err := f.e.pool.Exec(t.Context(),
		`INSERT INTO attachments (board_id, card_id, filename, content_type, size_bytes, storage_key, uploaded_by, created_at)
		 SELECT $1, $2, 'bulk-' || n || '.txt', 'text/plain', 1, 'key-' || n, $3, now() - interval '60 days' FROM generate_series(1, 250) n`,
		f.boardID, f.cardID, f.bob.id)
	if err != nil {
		t.Fatal(err)
	}
	before := url.QueryEscape(time.Now().Format(time.RFC3339))

	if preview := f.bob.expect(http.StatusOK, "GET", "/api/me/files/cleanup?before="+before, nil); preview["count"] != float64(250) {
		t.Errorf("preview %v, want 250 files", preview)
	}
	first := f.bob.expect(http.StatusOK, "POST", "/api/me/files/cleanup?before="+before, nil)
	if first["count"] != float64(200) || first["remaining"] != float64(50) || first["bytes"] != float64(200) {
		t.Errorf("first run %v, want 200 deleted and 50 remaining", first)
	}
	second := f.bob.expect(http.StatusOK, "POST", "/api/me/files/cleanup?before="+before, nil)
	if second["count"] != float64(50) || second["remaining"] != float64(0) {
		t.Errorf("second run %v, want the last 50", second)
	}
	if used, _ := storageOf(f.bob); used != 0 {
		t.Errorf("usage %v, want 0", used)
	}
}

// A time-based cleanup does not give other people's boards the default background.
func TestCleanUpLeavesPhotosInUseAlone(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	inUse := photoIDOf(t, f.owner.uploadBackgroundPhoto(f.boardID, pngBytes(t)))
	spare := photoIDOf(t, f.owner.uploadBackgroundPhoto(f.boardID, pngBytes(t)))
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"background": "image:" + inUse})
	if _, err := f.e.pool.Exec(t.Context(), `UPDATE background_photos SET created_at = now() - interval '60 days'`); err != nil {
		t.Fatal(err)
	}
	before := url.QueryEscape(time.Now().Format(time.RFC3339))

	if got := f.owner.expect(http.StatusOK, "GET", "/api/me/files/cleanup?before="+before, nil); got["count"] != float64(1) {
		t.Errorf("preview %v, want only the photo no board uses", got)
	}
	if got := f.owner.expect(http.StatusOK, "POST", "/api/me/files/cleanup?before="+before, nil); got["count"] != float64(1) || got["remaining"] != float64(0) {
		t.Errorf("cleanup %v", got)
	}
	if got := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["board"].(obj)["background"]; got != "image:"+inUse {
		t.Errorf("the board's background became %v", got)
	}
	f.owner.expectStatus(http.StatusNotFound, "DELETE", deleteMyFilePath("background_photo", spare), nil)
	// One by one it still goes, with the reset.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", deleteMyFilePath("background_photo", inUse), nil)
}
