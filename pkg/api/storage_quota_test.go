package api_test

import (
	"bytes"
	"net/http"
	"testing"
)

// quotaFile is a file of 600 KiB: one fits into a limit of 1 MiB, two do not.
func quotaFile() []byte { return bytes.Repeat([]byte("a"), 600<<10) }

func storageOf(c *client) (usedBytes, limitMB float64) {
	me := c.expect(http.StatusOK, "GET", "/api/me", nil)
	return numOf(c.t, me, "storage_used_bytes"), numOf(c.t, me, "storage_limit_mb")
}

func TestStorageIsUnlimitedByDefault(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	path := "/api/cards/" + f.cardID + "/attachments"
	for range 3 {
		f.bob.uploadOK(path, "a.txt", quotaFile())
	}
	if used, limit := storageOf(f.bob); used != 3*600<<10 || limit != 0 {
		t.Errorf("usage %v bytes of limit %v MiB, want 1843200 and no limit", used, limit)
	}
	if got := f.owner.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["storage_limit_mb"]; got != float64(0) {
		t.Errorf("default storage limit %v, want 0 (none)", got)
	}
}

func TestUploadOverTheStorageLimitIsRefused(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"storage_limit_mb": 1})
	path := "/api/cards/" + f.cardID + "/attachments"

	first := f.bob.uploadOK(path, "first.txt", quotaFile())
	status, body := f.bob.upload(path, "second.txt", quotaFile())
	if message, _ := body["error"].(string); status != http.StatusForbidden || message != "Your storage limit of 1 MiB is used up; delete files or ask an admin" {
		t.Fatalf("upload over the limit: %d %v", status, body)
	}
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files stored, want only the first (the refused file must be removed)", got)
	}
	if used, _ := storageOf(f.bob); used != 600<<10 {
		t.Errorf("usage %v, want the first file to stay", used)
	}
	// Other people have their own quota.
	f.owner.uploadOK(path, "ada.txt", quotaFile())

	// Deleting frees the space.
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/attachments/"+id(first), nil)
	f.bob.uploadOK(path, "third.txt", quotaFile())
}

func TestBackgroundPhotosCountAgainstTheStorageLimit(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	picture := pngBytes(t)
	f.bob.uploadOK("/api/boards/"+f.boardID+"/background-image", "bg.png", picture)
	if used, _ := storageOf(f.bob); used != float64(len(picture)) {
		t.Errorf("usage %v after a photo of %d bytes", used, len(picture))
	}

	// With the photo, a file of 1 MiB minus two photos and another photo fill the limit exactly.
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.bob.id, obj{"storage_limit_mb": 1})
	photoPath := "/api/boards/" + f.boardID + "/background-image"
	f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", "a.txt", bytes.Repeat([]byte("a"), 1<<20-2*len(picture)))
	f.bob.uploadOK(photoPath, "bg.png", picture)
	if status, _ := f.bob.upload(photoPath, "bg.png", picture); status != http.StatusForbidden {
		t.Errorf("photo over the limit: %d, want 403", status)
	}
}

func TestStorageLimitOfAUserOverridesTheServerSetting(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	path := "/api/cards/" + f.cardID + "/attachments"
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"storage_limit_mb": 1})
	f.bob.uploadOK(path, "a.txt", quotaFile())
	if status, _ := f.bob.upload(path, "b.txt", quotaFile()); status != http.StatusForbidden {
		t.Fatalf("upload over the server limit: %d", status)
	}

	bobsLimit := func() any {
		for _, listed := range f.owner.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
			if id(listed) == f.bob.id {
				return listed["storage_limit_mb"]
			}
		}
		t.Fatal("bob is not in the admin list")
		return nil
	}
	if got := bobsLimit(); got != nil {
		t.Errorf("limit without override: %v, want null", got)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.bob.id, obj{"storage_limit_mb": 2})
	f.bob.uploadOK(path, "b.txt", quotaFile())
	if _, limit := storageOf(f.bob); limit != 2 || bobsLimit() != float64(2) {
		t.Errorf("limit with override: %v, want 2", limit)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.bob.id, obj{"storage_limit_mb": 0})
	f.bob.uploadOK(path, "c.txt", quotaFile())
	if _, limit := storageOf(f.bob); limit != 0 {
		t.Errorf("override 0 should mean unlimited, got limit %v", limit)
	}

	// An unrelated change keeps the override, null removes it.
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.bob.id, obj{"is_admin": false})
	if got := bobsLimit(); got != float64(0) {
		t.Errorf("limit after an unrelated patch: %v, want 0", got)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.bob.id, obj{"storage_limit_mb": nil})
	if status, _ := f.bob.upload(path, "d.txt", quotaFile()); status != http.StatusForbidden {
		t.Errorf("upload after the override was removed: %d, want 403", status)
	}

	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/admin/users/"+f.bob.id, obj{"storage_limit_mb": -1})
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"storage_limit_mb": -1})
	f.bob.expect(http.StatusForbidden, "PATCH", "/api/admin/users/"+f.bob.id, obj{"storage_limit_mb": 0})
}

func TestAdminListShowsStorageUsage(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	f.bob.uploadOK("/api/cards/"+f.cardID+"/attachments", "a.txt", quotaFile())
	for _, listed := range f.owner.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
		want := float64(0)
		if id(listed) == f.bob.id {
			want = 600 << 10
		}
		if listed["storage_used_bytes"] != want {
			t.Errorf("%v uses %v bytes, want %v", listed["name"], listed["storage_used_bytes"], want)
		}
	}
}

// Uploads of one user take turns at the quota check: of many that would each fit alone, exactly
// the ones that fit together are recorded, and the files of the others are removed again.
func TestParallelUploadsCannotPassTheStorageLimitTogether(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"storage_limit_mb": 1})
	path := "/api/cards/" + f.cardID + "/attachments"
	const fileSize = 400 << 10 // two fit into 1 MiB, three do not

	requests := make([]func() int, 8)
	for i := range requests {
		requests[i] = func() int {
			status, _ := f.bob.upload(path, "a.txt", bytes.Repeat([]byte("a"), fileSize))
			return status
		}
	}
	created := 0
	for _, status := range raceStatuses(requests...) {
		switch status {
		case http.StatusCreated:
			created++
		case http.StatusForbidden:
		default:
			t.Errorf("parallel upload: status %d", status)
		}
	}
	if created != 2 {
		t.Errorf("%d uploads recorded, want 2", created)
	}
	if used, _ := storageOf(f.bob); used != 2*fileSize {
		t.Errorf("usage %v, want %d", used, 2*fileSize)
	}
	if got := storedFiles(f.e); got != 2 {
		t.Errorf("%d files stored, want 2", got)
	}
}
