package api_test

import (
	"net/http"
	"testing"
)

// TestAccessMatrixOfAnInbox is the access matrix with a fourth owner kind: the inbox of the
// board owner. Nobody has any access to it, whatever the relation to the person (a team, a
// membership, an instance board next to it), but the owner on the three actions of the card
// that the door opens.
func TestAccessMatrixOfAnInbox(t *testing.T) {
	t.Parallel()
	f := newMatrixFixture(t)
	owner := f.clients[relOwner]
	boardID := f.e.insertID(`INSERT INTO boards (kind, title, owner_user_id, created_by, link_previews_enabled)
		VALUES ('inbox', 'Inbox', $1, $1, false) RETURNING id`, owner.id)
	listID := f.e.insertID(`INSERT INTO lists (board_id, title, position) VALUES ($1, 'Inbox', 1) RETURNING id`, boardID)
	cardID := f.e.insertID(`INSERT INTO cards (list_id, board_id, number, title, position) VALUES ($1, $2, 1, 'Private', 1) RETURNING id`, listID, boardID)
	inbox := matrixBoard{kind: "inbox", visibility: "members", boardID: boardID, cardID: cardID}

	openedByTheDoor := map[string]bool{"read a card": true, "edit a card": true, "comment on a card": true}
	for _, relation := range relations {
		c := f.clients[relation]
		for _, a := range matrixActions {
			var body any
			if a.body != nil {
				body = a.body(f, inbox)
			}
			want := http.StatusNotFound
			switch {
			case relation == relAnonymous:
				want = http.StatusUnauthorized
			case relation == relOwner && openedByTheDoor[a.name]:
				want = a.success
			}
			if got := c.do(a.method, a.path(f, inbox), body, nil); got != want {
				t.Errorf("inbox, %s: %s: status %d, want %d", relation, a.name, got, want)
			}
		}
	}
}
