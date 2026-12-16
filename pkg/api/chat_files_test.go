package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/orphans"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

// uploadChatFile uploads a draft to the channel and returns its id.
func (c *client) uploadChatFile(channelID string) string {
	c.t.Helper()
	return id(c.uploadOK("/api/chat/channels/"+channelID+"/files", "shot.png", pngBytes(c.t)))
}

// sayWithFiles posts a message with the drafts as its files.
func (c *client) sayWithFiles(channelID, body string, fileIDs ...string) obj {
	c.t.Helper()
	return c.expect(http.StatusCreated, "POST", "/api/chat/channels/"+channelID+"/messages", obj{"body": body, "file_ids": fileIDs})
}

func filesOf(t testing.TB, message obj) []any { return listOf(t, message, "files") }

func TestChatFilesBelongToTheirMessageAfterSending(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	draft := f.bob.uploadChatFile(f.teamChannel)
	path := "/api/chat/files/" + draft

	// A draft is its uploader's alone, and no cache keeps it.
	if resp, _ := f.bob.fetch(path); resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("uploader's draft: %d, Cache-Control %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if resp, _ := f.ada.fetch(path); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a teammate reads a draft: %d, want 404", resp.StatusCode)
	}

	message := f.bob.sayWithFiles(f.teamChannel, "look", draft)
	files := filesOf(t, message)
	if len(files) != 1 || files[0].(obj)["id"] != draft || files[0].(obj)["content_type"] != "image/png" || files[0].(obj)["filename"] != "shot.png" {
		t.Fatalf("created message: %v", message)
	}
	// The same files come with a single message, a page and a thread.
	f.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(message), nil)
	page := f.ada.expect(http.StatusOK, "GET", "/api/chat/channels/"+f.teamChannel+"/messages", nil)
	if got := filesOf(t, objsOf(t, page, "messages")[0]); len(got) != 1 {
		t.Errorf("page of messages: %v", page)
	}
	reply := f.bob.expect(http.StatusCreated, "POST", "/api/chat/channels/"+f.teamChannel+"/messages",
		obj{"body": "", "parent_id": id(message), "file_ids": []string{f.bob.uploadChatFile(f.teamChannel)}})
	replies := f.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(message)+"/replies", nil)
	if got := filesOf(t, objsOf(t, replies, "messages")[0]); id(reply) != id(objsOf(t, replies, "messages")[0]) || len(got) != 1 {
		t.Errorf("replies: %v", replies)
	}

	// Once sent, the whole channel reads it, with the download rules of any attachment.
	resp, body := f.ada.fetch(path)
	if resp.StatusCode != http.StatusOK || len(body) == 0 || resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("Content-Security-Policy") != "sandbox" || resp.Header.Get("Content-Disposition") != `inline; filename=shot.png` {
		t.Errorf("download: %d, headers %v", resp.StatusCode, resp.Header)
	}
	if resp.Header.Get("Cache-Control") == "no-store" {
		t.Errorf("a sent file is still no-store")
	}
}

func TestChatFilesAreNotInlineUnlessTheyAreImages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	upload := id(f.bob.uploadOK("/api/chat/channels/"+f.teamChannel+"/files", "page.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)))
	resp, _ := f.bob.fetch("/api/chat/files/" + upload)
	if resp.Header.Get("Content-Disposition") != `attachment; filename=page.svg` || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("svg headers: %v", resp.Header)
	}
}

func TestChatFilesFollowTheAccessToTheChannel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	secret := createBoard(f.ada, obj{"title": "Secret"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+secret+"/members", obj{"user_id": f.cy.id, "role": "viewer"})
	secretChannel := f.ada.channelNamed("Secret")
	sent := id(filesOf(t, f.ada.sayWithFiles(secretChannel, "plans", f.ada.uploadChatFile(secretChannel)))[0].(obj))
	teamFile := id(filesOf(t, f.ada.sayWithFiles(f.teamChannel, "hi", f.ada.uploadChatFile(f.teamChannel)))[0].(obj))

	// A viewer reads but does not upload.
	if resp, _ := f.cy.fetch("/api/chat/files/" + sent); resp.StatusCode != http.StatusOK {
		t.Errorf("viewer download: %d, want 200", resp.StatusCode)
	}
	if status, _ := f.cy.upload("/api/chat/channels/"+secretChannel+"/files", "a.png", pngBytes(t)); status != http.StatusForbidden {
		t.Errorf("viewer upload: %d, want 403", status)
	}
	// Someone outside is told nothing.
	for name, who := range map[string]*client{"outsider": f.outsider, "member of another channel": f.cy} {
		if resp, _ := who.fetch("/api/chat/files/" + teamFile); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s downloads a team file: %d, want 404", name, resp.StatusCode)
		}
		if status, _ := who.upload("/api/chat/channels/"+f.teamChannel+"/files", "a.png", pngBytes(t)); status != http.StatusNotFound {
			t.Errorf("%s uploads to the team: %d, want 404", name, status)
		}
	}
	if resp, _ := e.newClient().fetch("/api/chat/files/" + teamFile); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("logged out download: %d, want 401", resp.StatusCode)
	}

	// Leaving the team ends the access to what was sent while a member.
	if resp, _ := f.bob.fetch("/api/chat/files/" + teamFile); resp.StatusCode != http.StatusOK {
		t.Fatalf("member download: %d", resp.StatusCode)
	}
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID+"/members/"+f.bob.id, nil)
	if resp, _ := f.bob.fetch("/api/chat/files/" + teamFile); resp.StatusCode != http.StatusNotFound {
		t.Errorf("former member download: %d, want 404", resp.StatusCode)
	}
}

func TestChatFilesCanOnlyBeTakenByTheirUploaderOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	bobs := f.bob.uploadChatFile(f.teamChannel)
	adas := f.ada.uploadChatFile(f.teamChannel)
	elsewhere := f.ada.uploadChatFile(f.ada.channelNamed("Sprint"))
	path := "/api/chat/channels/" + f.teamChannel + "/messages"

	for name, fileID := range map[string]string{
		"someone else's draft": adas,
		"a draft of a channel": elsewhere,
		"not an id":            "nope",
		"an unknown id":        "00000000-0000-4000-8000-000000000000",
	} {
		if status := f.bob.do("POST", path, obj{"body": "x", "file_ids": []string{bobs, fileID}}, nil); status != http.StatusBadRequest {
			t.Errorf("taking %s: %d, want 400", name, status)
		}
	}
	// Nothing was sent, nothing taken.
	if got := listOf(t, f.ada.expect(http.StatusOK, "GET", path, nil), "messages"); len(got) != 0 {
		t.Fatalf("%d messages after refused requests", len(got))
	}
	message := f.bob.sayWithFiles(f.teamChannel, "once", bobs, bobs)
	if got := len(filesOf(t, message)); got != 1 {
		t.Errorf("a repeated id gave %d files", got)
	}
	f.bob.expect(http.StatusBadRequest, "POST", path, obj{"body": "again", "file_ids": []string{bobs}})

	// Neither text nor files, or too many files, is no message.
	f.bob.expect(http.StatusBadRequest, "POST", path, obj{"body": " "})
	var tooMany []string
	for range 11 {
		tooMany = append(tooMany, "00000000-0000-4000-8000-000000000000")
	}
	f.bob.expect(http.StatusBadRequest, "POST", path, obj{"body": "x", "file_ids": tooMany})
}

func TestChatMessagesHoldTenFilesAndEditsAddOrRemoveFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	var drafts []string
	for range 10 {
		drafts = append(drafts, f.bob.uploadChatFile(f.teamChannel))
	}
	if status, _ := f.bob.upload("/api/chat/channels/"+f.teamChannel+"/files", "a.png", pngBytes(t)); status != http.StatusBadRequest {
		t.Errorf("an eleventh unsent file: %d, want 400", status)
	}
	message := f.bob.sayWithFiles(f.teamChannel, "ten", drafts...)
	// A message is full: an edit cannot add an eleventh.
	extra := f.bob.uploadChatFile(f.teamChannel)
	f.bob.expect(http.StatusBadRequest, "PATCH", "/api/chat/messages/"+id(message), obj{"body": "ten", "file_ids": []string{extra}})

	stream := f.ada.mustOpenStream("")
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/files/"+drafts[0], nil)
	if got := stream.next(); got["type"] != "message.updated" || got["message_id"] != id(message) {
		t.Errorf("removing a file sent %v", got)
	}
	if got := len(filesOf(t, f.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(message), nil))); got != 10 {
		t.Errorf("%d files after removing one, want 9 and the placeholder of the removed one", got)
	}
	// Editing the text keeps the files, and an edit can add the one that was refused.
	edited := f.bob.expect(http.StatusOK, "PATCH", "/api/chat/messages/"+id(message), obj{"body": "nine", "file_ids": []string{extra}})
	if got := len(filesOf(t, edited)); got != 11 {
		t.Errorf("edited message has %d files, want 10 and a placeholder", got)
	}
	// Only the author removes a file, and only while they may write.
	f.ada.expect(http.StatusNotFound, "DELETE", "/api/chat/files/"+drafts[1], nil)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/files/"+drafts[1], nil)

	// A message without text keeps its last file as a placeholder, which cannot go as well.
	bare := f.bob.sayWithFiles(f.teamChannel, "", f.bob.uploadChatFile(f.teamChannel))
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/files/"+id(filesOf(t, bare)[0].(obj)), nil)
	f.bob.expect(http.StatusBadRequest, "DELETE", "/api/chat/files/"+id(filesOf(t, bare)[0].(obj)), nil)
	f.bob.expect(http.StatusBadRequest, "PATCH", "/api/chat/messages/"+id(bare), obj{"body": ""})
}

func TestChatFilesCountAgainstTheUploadersQuota(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.ada.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"storage_limit_mb": 1})
	// Ada is the first account, so an instance admin.
	path := "/api/chat/channels/" + f.teamChannel + "/files"

	first := id(f.bob.uploadOK(path, "a.txt", quotaFile()))
	if used, _ := storageOf(f.bob); used != 600<<10 {
		t.Fatalf("usage %v after a chat file, want it counted", used)
	}
	if status, _ := f.bob.upload(path, "b.txt", quotaFile()); status != http.StatusForbidden {
		t.Errorf("upload over the quota: %d, want 403", status)
	}
	if got := storedFiles(e); got != 1 {
		t.Errorf("the refused upload left %d files, want 1", got)
	}
	// Other people have their own quota.
	f.ada.uploadOK(path, "c.txt", quotaFile())

	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/files/"+first, nil)
	if used, _ := storageOf(f.bob); used != 0 {
		t.Errorf("usage %v after deleting the file", used)
	}
}

func TestChatFilesAreLimitedByTheUploadSize(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	big := make([]byte, 2<<20)
	if status, _ := f.bob.upload("/api/chat/channels/"+f.teamChannel+"/files", "big.bin", big); status != http.StatusRequestEntityTooLarge {
		t.Errorf("upload over max_upload_mb: %d, want 413", status)
	}
	if got := storedFiles(e); got != 0 {
		t.Errorf("%d files left", got)
	}
}

func TestDeletingAMessageDeletesItsFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	message := f.bob.sayWithFiles(f.teamChannel, "bye", f.bob.uploadChatFile(f.teamChannel), f.bob.uploadChatFile(f.teamChannel))
	fileID := id(filesOf(t, message)[0].(obj))
	if got := storedFiles(e); got != 2 {
		t.Fatalf("%d stored files, want 2", got)
	}

	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/messages/"+id(message), nil)
	if got := storedFiles(e); got != 0 {
		t.Errorf("%d stored files after deleting the message", got)
	}
	if resp, _ := f.ada.fetch("/api/chat/files/" + fileID); resp.StatusCode != http.StatusNotFound {
		t.Errorf("download of a deleted message's file: %d, want 404", resp.StatusCode)
	}
	if got := filesOf(t, f.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(message), nil)); len(got) != 0 {
		t.Errorf("a deleted message lists %d files", len(got))
	}
}

func TestDeletingTheTeamOrBoardOfAChannelDeletesItsFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	sprint := f.ada.channelNamed("Sprint")
	solo := createBoard(f.ada, obj{"title": "Solo"})
	soloChannel := f.ada.channelNamed("Solo")
	f.ada.sayWithFiles(soloChannel, "x", f.ada.uploadChatFile(soloChannel))
	f.ada.sayWithFiles(sprint, "y", f.ada.uploadChatFile(sprint))
	f.ada.sayWithFiles(f.teamChannel, "z", f.ada.uploadChatFile(f.teamChannel))
	f.ada.uploadChatFile(f.teamChannel)

	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+solo, nil)
	if got := storedFiles(e); got != 3 {
		t.Errorf("%d files after deleting a board, want 3", got)
	}
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID, nil)
	if got := storedFiles(e); got != 0 {
		t.Errorf("%d files after deleting the team with its board, want 0", got)
	}
}

func TestUnsentChatFilesAreSweptAfterADay(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	kept := f.bob.sayWithFiles(f.teamChannel, "sent", f.bob.uploadChatFile(f.teamChannel))
	draft := f.bob.uploadChatFile(f.teamChannel)
	recent := f.bob.uploadChatFile(f.teamChannel)
	for _, fileID := range []string{id(filesOf(t, kept)[0].(obj)), draft} {
		if _, err := e.pool.Exec(t.Context(), `UPDATE chat_files SET created_at = now() - interval '2 days' WHERE id = $1`, fileID); err != nil {
			t.Fatal(err)
		}
	}

	store, err := storage.NewFilesystem(e.filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	// A server's workers sweep once when they start.
	sweeper := httptest.NewServer(api.New(t.Context(), e.pool, config.Config{MaxUploadMB: 1}, store))
	t.Cleanup(sweeper.Close)
	waitForState(t, "the sweep to leave the sent file and the recent draft", func() (bool, any) { return storedFiles(e) == 2, storedFiles(e) })
	if resp, _ := f.bob.fetch("/api/chat/files/" + draft); resp.StatusCode != http.StatusNotFound {
		t.Errorf("swept draft: %d, want 404", resp.StatusCode)
	}
	if resp, _ := f.bob.fetch("/api/chat/files/" + recent); resp.StatusCode != http.StatusOK {
		t.Errorf("recent draft: %d, want 200", resp.StatusCode)
	}
}

func TestOrphanCheckKnowsChatFiles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.bob.sayWithFiles(f.teamChannel, "kept", f.bob.uploadChatFile(f.teamChannel))
	store, err := storage.NewFilesystem(e.filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	report, err := orphans.Check(t.Context(), e.pool, store)
	if err != nil || len(report.Orphans) != 0 || len(report.Missing) != 0 {
		t.Errorf("orphan check: %+v, %v", report, err)
	}
}

// The edit passes its ownership check, then the message is deleted (here: by a transaction that
// holds the message's row) before the edit's transaction gets to it.
func TestAnEditCannotAttachFilesToAMessageDeletedMeanwhile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	message := f.bob.say(f.teamChannel, "soon gone")
	draft := f.bob.uploadChatFile(f.teamChannel)

	deleter, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer deleter.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	if _, err := deleter.Exec(t.Context(), `UPDATE chat_messages SET body = '', deleted_at = now() WHERE id = $1`, id(message)); err != nil {
		t.Fatal(err)
	}
	status := make(chan int)
	go func() {
		status <- f.bob.do("PATCH", "/api/chat/messages/"+id(message), obj{"body": "edited", "file_ids": []string{draft}}, nil)
	}()
	waitForLockWaits(t, e, 1)
	if err := deleter.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := <-status; got != http.StatusNotFound {
		t.Fatalf("edit of a message deleted meanwhile: %d, want 404", got)
	}
	var attached int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM chat_files WHERE message_id IS NOT NULL`).Scan(&attached); err != nil || attached != 0 {
		t.Errorf("%d files attached to the deleted message (%v)", attached, err)
	}
	// And a file that did end up on a deleted message is neither downloadable nor listed.
	orphan := f.bob.sayWithFiles(f.teamChannel, "x", f.bob.uploadChatFile(f.teamChannel))
	fileID := id(filesOf(t, orphan)[0].(obj))
	if _, err := e.pool.Exec(t.Context(), `UPDATE chat_messages SET deleted_at = now() WHERE id = $1`, id(orphan)); err != nil {
		t.Fatal(err)
	}
	if resp, _ := f.ada.fetch("/api/chat/files/" + fileID); resp.StatusCode != http.StatusNotFound {
		t.Errorf("download of a file of a deleted message: %d, want 404", resp.StatusCode)
	}
	if got := filesOf(t, f.ada.expect(http.StatusOK, "GET", "/api/chat/messages/"+id(orphan), nil)); len(got) != 0 {
		t.Errorf("a deleted message lists %d files", len(got))
	}
}

func TestADraftOnlyDeleteLeavesFilesThatAMessageTook(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	secret := createBoard(f.ada, obj{"title": "Secret"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+secret+"/members", obj{"user_id": f.cy.id, "role": "viewer"})
	secretChannel := f.ada.channelNamed("Secret")
	adasDraft := f.ada.uploadChatFile(secretChannel)

	sent := id(filesOf(t, f.bob.sayWithFiles(f.teamChannel, "kept", f.bob.uploadChatFile(f.teamChannel)))[0].(obj))
	draft := f.bob.uploadChatFile(f.teamChannel)
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/files/"+sent+"?draft=true", nil)
	if got := storedFiles(e); got != 3 {
		t.Fatalf("%d files after a draft-only delete of a sent file, want 3", got)
	}
	f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/files/"+draft+"?draft=true", nil)
	if got := storedFiles(e); got != 2 {
		t.Errorf("%d files after a draft-only delete of a draft, want 2", got)
	}
	// A viewer is told the same about somebody's draft as about an unknown id.
	f.cy.expect(http.StatusNotFound, "DELETE", "/api/chat/files/"+adasDraft, nil)
	f.cy.expect(http.StatusNotFound, "DELETE", "/api/chat/files/00000000-0000-4000-8000-000000000000", nil)
}
