package api_test

import (
	"net/http"
	"testing"
)

// vetoPreviewsAtCommit makes the commit of every preview row whose address contains "veto" and
// that matches the condition (SQL over NEW) fail.
func vetoPreviewsAtCommit(f previewFixture, condition string) {
	f.e.t.Helper()
	_, err := f.e.pool.Exec(f.e.t.Context(), `
		CREATE FUNCTION veto_link_previews() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.url LIKE '%veto%' AND (`+condition+`) THEN RAISE EXCEPTION 'vetoed'; END IF;
			RETURN NULL;
		END $$;
		CREATE CONSTRAINT TRIGGER veto_link_previews AFTER INSERT OR UPDATE ON link_previews
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION veto_link_previews()`)
	if err != nil {
		f.e.t.Fatal(err)
	}
}

// expectEvents reads the next events of the stream and compares their types.
func expectEvents(stream *eventStream, types ...string) {
	stream.t.Helper()
	for _, want := range types {
		if got := stream.next(); got["type"] != want {
			stream.t.Fatalf("got %v, want %s", got, want)
		}
	}
}

// refetch lets the previews of the card expire and touches the card, which queues the fetch.
func (f previewFixture) refetch(cardID string) {
	f.e.t.Helper()
	if _, err := f.e.pool.Exec(f.e.t.Context(), `UPDATE link_previews SET expires_at = now() - interval '1 minute'`); err != nil {
		f.e.t.Fatal(err)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"description": "again"})
}

func TestLinkPreviewEventIsSentOnlyIfThePreviewCommits(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	vetoPreviewsAtCommit(f, "NEW.error IS NULL")
	stream := f.owner.mustOpenStream(f.boardID)

	f.addCard(f.todo, f.site.URL+"/veto")
	expectEvents(stream, "card.created")
	waitFor(t, "the fetch", func() bool { return f.site.hits.Load() == 1 })
	stream.expectNoEvent()

	f.addCard(f.todo, f.site.URL+"/fine")
	expectEvents(stream, "card.created", "board.updated")
}

func TestFailedLinkPreviewEventIsSentOnlyIfTheFailureCommits(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	vetoPreviewsAtCommit(f, "NEW.error IS NOT NULL")
	stream := f.owner.mustOpenStream(f.boardID)

	// A preview that shows is cleared by a failed refetch; the veto stops that and its event.
	vetoed := f.addCard(f.todo, f.site.URL+"/veto")
	expectEvents(stream, "card.created", "board.updated")
	f.site.status.Store(http.StatusInternalServerError)
	f.refetch(vetoed)
	expectEvents(stream, "card.updated")
	waitFor(t, "the refetch", func() bool { return f.site.hits.Load() == 2 })
	stream.expectNoEvent()
	var isStillStored bool
	f.e.pool.QueryRow(t.Context(), `SELECT error IS NULL AND title <> '' FROM link_previews WHERE url LIKE '%veto%'`).Scan(&isStillStored)
	if !isStillStored {
		t.Fatal("the vetoed failure changed the stored preview")
	}

	// The same without the veto announces it.
	f.site.status.Store(http.StatusOK)
	fine := f.addCard(f.todo, f.site.URL+"/fine")
	expectEvents(stream, "card.created", "board.updated")
	f.site.status.Store(http.StatusInternalServerError)
	f.refetch(fine)
	expectEvents(stream, "card.updated", "board.updated")
}

func TestFailedLinkPreviewThatClearedNothingSendsNoEvent(t *testing.T) {
	t.Parallel()
	f := newPreviewFixture(t)
	broken := newPreviewSite(t, http.StatusInternalServerError)
	stream := f.owner.mustOpenStream(f.boardID)

	f.addCard(f.todo, broken.URL+"/down")
	expectEvents(stream, "card.created")
	waitFor(t, "the fetch", func() bool { return broken.hits.Load() == 1 })
	stream.expectNoEvent()
}
