package api_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"net/http"
	"testing"
)

// noisePNG is a picture that stays large after the fetcher re-encodes it as a JPEG.
func noisePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 300, 300))
	for y := range 300 {
		for x := range 300 {
			img.SetRGBA(x, y, color.RGBA{uint8(rand.IntN(256)), uint8(rand.IntN(256)), uint8(rand.IntN(256)), 255})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestPicturesOverTheSizeSettingAreNotStored(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	f.site.photo = noisePNG(t)

	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"link_preview_image_max_kb": 15})
	f.owner.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"link_preview_image_max_kb": 5121})
	f.bob.expect(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"link_preview_image_max_kb": 16})
	if got := f.owner.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["link_preview_image_max_kb"]; got != float64(5120) {
		t.Fatalf("default: %v", got)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"link_preview_image_max_kb": 16})
	small := f.addCard(f.todo, f.site.URL+"/big")
	preview := f.waitForPreviews(small, 1)[0].(obj)
	if preview["has_image"] != false || preview["title"] != "Page /big" {
		t.Errorf("a picture over the limit: %v", preview)
	}
	if got := storedFiles(f.e); got != 0 {
		t.Errorf("%d files stored, want none", got)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"link_preview_image_max_kb": 5120})
	other := f.addCard(f.todo, f.site.URL+"/big2")
	if preview := f.waitForPreviews(other, 1)[0].(obj); preview["has_image"] != true {
		t.Errorf("a picture within the limit: %v", preview)
	}
}
