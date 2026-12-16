package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// photoBoard is a fake board whose photo background exists in two sizes at the given addresses.
func photoBoard(boardID, smallURL, bigURL string) obj {
	board := fakeBoard(boardID, "Photo board")
	board["prefs"] = obj{
		"backgroundTopColor": "#1d2b64", "backgroundImage": smallURL,
		"backgroundImageScaled": []obj{{"width": 2560, "url": bigURL}, {"width": 400, "url": smallURL}},
	}
	return board
}

// backgroundOf returns the board's background and how many card-less attachments (photos) it has.
func backgroundOf(t *testing.T, e *env, boardID any) (background string, photos int) {
	t.Helper()
	err := e.pool.QueryRow(context.Background(),
		`SELECT b.background, (SELECT count(*) FROM background_photos p WHERE p.owner_user_id = b.owner_user_id OR p.owner_team_id = b.owner_team_id) FROM boards b WHERE b.id = $1`,
		boardID).Scan(&background, &photos)
	if err != nil {
		t.Fatal(err)
	}
	return background, photos
}

func importOneBoard(t *testing.T, ada *client) obj {
	t.Helper()
	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}}, "mapping": obj{}})
	return waitForImport(t, ada)["boards"].([]any)[0].(obj)
}

func TestAccountImportCopiesThePhotoBackground(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	picture := pngBytes(t)
	fake.handlePublic("/photos/big.png", func(w http.ResponseWriter, r *http.Request) { w.Write(picture) })
	fake.handlePublic("/photos/small.png", func(w http.ResponseWriter, r *http.Request) {
		t.Error("the small size was fetched; the one that is wide enough is preferred")
	})
	serveBoard(t, fake, photoBoard(fakeBoardOne, fake.server.URL+"/photos/small.png", fake.server.URL+"/photos/big.png"), "")

	board := importOneBoard(t, ada)

	background, photos := backgroundOf(t, e, board["board_id"])
	if !strings.HasPrefix(background, "image:") || photos != 1 {
		t.Fatalf("background %q with %d photos", background, photos)
	}
	for _, warning := range toStrings(board["warnings"]) {
		if strings.Contains(warning, "photo") {
			t.Errorf("unexpected photo warning: %s", warning)
		}
	}
}

func TestAccountImportKeepsAGradientWhenThePhotoIsNotAnImage(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	fake.handlePublic("/photos/big.png", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>not a photo</html>")) })
	serveBoard(t, fake, photoBoard(fakeBoardOne, fake.server.URL+"/photos/small.png", fake.server.URL+"/photos/big.png?sig=secret"), "")

	board := importOneBoard(t, ada)

	if background, photos := backgroundOf(t, e, board["board_id"]); background != "gradient:night" || photos != 0 {
		t.Fatalf("background %q with %d photos", background, photos)
	}
	warnings := strings.Join(toStrings(board["warnings"]), "\n")
	if !strings.Contains(warnings, `"Photo board"`) || strings.Contains(warnings, "secret") || strings.Contains(warnings, "big.png") {
		t.Errorf("the warning names the board and nothing of the address: %s", warnings)
	}
}

func TestAccountImportDoesNotFetchPhotosFromOtherHosts(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the photo was fetched from another host: %s", r.URL)
	}))
	defer elsewhere.Close()
	serveBoard(t, fake, photoBoard(fakeBoardOne, elsewhere.URL+"/small.png", elsewhere.URL+"/big.png"), "")

	board := importOneBoard(t, ada)

	if background, _ := backgroundOf(t, e, board["board_id"]); background != "gradient:night" {
		t.Fatalf("background %q", background)
	}
	if !strings.Contains(strings.Join(toStrings(board["warnings"]), "\n"), `"Photo board"`) {
		t.Errorf("warnings: %v", board["warnings"])
	}
}

func TestFileImportCopiesThePublicPhotoBackground(t *testing.T) {
	t.Parallel()
	fake := newFakeTrello(t)
	e := newEnv(t, withConfig(fake.config()), withWorkers(nil))
	ada := e.register("ada")
	picture := pngBytes(t)
	fake.handlePublic("/photos/big.png", func(w http.ResponseWriter, r *http.Request) { w.Write(picture) })

	export := photoBoard(fakeBoardOne, fake.server.URL+"/photos/small.png", fake.server.URL+"/photos/big.png")
	status, board, warnings := ada.importTrelloFile(jsonOf(t, export), nil)
	if status != http.StatusCreated || !strings.HasPrefix(board["background"].(string), "image:") {
		t.Fatalf("import: %d, background %v", status, board["background"])
	}
	if strings.Contains(strings.Join(warnings, "\n"), "photo") {
		t.Errorf("warnings of a copied photo: %v", warnings)
	}

	// A photo that is not an image leaves the gradient.
	fake.handlePublic("/photos/big.png", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("nope")) })
	status, board, warnings = ada.importTrelloFile(jsonOf(t, export), nil)
	if status != http.StatusCreated || board["background"] != "gradient:night" {
		t.Fatalf("import with a bad photo: %d, background %v", status, board["background"])
	}
	if !strings.Contains(strings.Join(warnings, "\n"), `Board "Photo board": the photo background`) {
		t.Errorf("the answer should warn about the photo: %v", warnings)
	}
}

func jsonOf(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
