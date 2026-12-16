package api_test

import (
	"net/http"
	"testing"
)

func TestPreviewPicturesDoNotCountTowardsStorage(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	used := func(who *client) float64 {
		return numOf(t, who.expect(http.StatusOK, "GET", "/api/me", nil), "storage_used_bytes")
	}
	before := [2]float64{used(f.owner), used(f.bob)}
	address := f.site.URL + "/quota"
	cardID := f.addCard(f.todo, address)
	f.waitForPreviews(cardID, 1)
	if got := storedFiles(f.e); got != 1 {
		t.Fatalf("%d files stored, want the picture", got)
	}
	if after := [2]float64{used(f.owner), used(f.bob)}; after != before {
		t.Errorf("a stored preview changed the storage used: %v then %v", before, after)
	}

	// Deleting it leaves the usage as it was, too.
	f.bob.expect(http.StatusOK, "POST", "/api/cards/"+cardID+dismissPath, obj{"url": address})
	if after := [2]float64{used(f.owner), used(f.bob)}; after != before {
		t.Errorf("a dismissal changed the storage used: %v then %v", before, after)
	}
}
