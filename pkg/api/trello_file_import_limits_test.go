package api_test

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTrelloUploadLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	// A file over the export limit is refused after reading just enough of it to know.
	tooBigExport := []byte(`{"name": "x", "desc": "` + strings.Repeat("a", 26<<20) + `"}`)
	if status, _ := ada.uploadTrello("/api/import/trello/preview", tooBigExport, nil); status != http.StatusBadRequest {
		t.Fatalf("export over the limit: status %d", status)
	}

	// A request body over the route's limit, here by an extra part, is cut off by the server.
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	junk, _ := form.CreateFormField("junk")
	junk.Write(bytes.Repeat([]byte("a"), 27<<20))
	form.Close()
	req, err := http.NewRequest("POST", ada.url+"/api/import/trello/preview", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Requested-With", "lanes")
	resp, err := ada.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("body over the limit: status %d", resp.StatusCode)
	}
}

func TestTrelloPreviewSuggestionsHideEmailAndAdminFlag(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	e.register("bobbuilder")

	_, preview := ada.uploadTrello("/api/import/trello/preview", trelloFixture(t, "board.json"), nil)
	for _, member := range objsOf(t, preview, "members") {
		for _, suggestion := range listOf(t, member, "suggestions") {
			if len(suggestion.(obj)) != 4 {
				t.Fatalf("a suggestion has only id, name, avatar_color and avatar_url: %v", suggestion)
			}
		}
	}
}

// Worst case for the suggestions: every member and every candidate user have the same name.
func TestTrelloPreviewWithManyMembersAndCandidatesIsFast(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	_, err := e.pool.Exec(context.Background(),
		`INSERT INTO users (email, name, password_hash)
		 SELECT 'same' || g || '@example.com', 'Same Name', 'x' FROM generate_series(1, 5000) g`)
	if err != nil {
		t.Fatal(err)
	}
	var members []string
	for i := range 1000 {
		members = append(members, fmt.Sprintf(`{"id": "%024x", "fullName": "Same Name", "username": "same%d"}`, i, i))
	}
	export := `{"name": "Crowd", "members": [` + strings.Join(members, ",") + `]}`

	started := time.Now()
	status, preview := ada.uploadTrello("/api/import/trello/preview", []byte(export), nil)

	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, preview)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("preview took %v", elapsed)
	}
	for _, member := range listOf(t, preview, "members") {
		if got := len(listOf(t, member.(obj), "suggestions")); got != 3 {
			t.Fatalf("a member got %d suggestions, want 3", got)
		}
	}
}
