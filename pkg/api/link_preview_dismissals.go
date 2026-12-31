package api

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/linkpreview"
)

// maxDismissedPreviews bounds the dismissals of one card, so that repeated edits cannot grow them
// without end.
const maxDismissedPreviews = 50

func (s *Server) registerLinkPreviewDismissalRoutes() {
	s.routeAuthed("POST /api/cards/{id}/dismissed-link-previews", s.dismissLinkPreview)
	s.routeAuthed("DELETE /api/cards/{id}/dismissed-link-previews", s.restoreLinkPreviews)
}

type dismissLinkPreviewRequest struct {
	URL string `json:"url" doc:"The address of one of the card's link previews."`
}

// dismissLinkPreview removes one preview from a card, like the cross on a Slack preview.
func (s *Server) dismissLinkPreview(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	var body dismissLinkPreviewRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	addresses, err := normalizeAddresses([]string{body.URL})
	if err != nil {
		return err
	}
	var saved cardDetail
	var unusedKeys []string
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if err := recordDismissals(r.Context(), tx, cardID, addresses); err != nil {
			return err
		}
		if err := refreshCardLinks(r.Context(), tx, cardID); err != nil {
			return err
		}
		if unusedKeys, err = deleteUnusedLinkPreviews(r.Context(), tx, boardID, addresses); err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventCardUpdated, CardID: cardID}); err != nil {
			return err
		}
		saved, err = loadCardDetail(r.Context(), tx, me, boardID, cardID)
		return err
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), unusedKeys)
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// restoreLinkPreviews lets a card show previews of all its addresses again.
func (s *Server) restoreLinkPreviews(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	var saved cardDetail
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM card_preview_dismissals WHERE card_id = $1`, cardID); err != nil {
			return err
		}
		if err := refreshCardLinks(r.Context(), tx, cardID); err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventCardUpdated, CardID: cardID}); err != nil {
			return err
		}
		saved, err = loadCardDetail(r.Context(), tx, me, boardID, cardID)
		return err
	})
	if err != nil {
		return err
	}
	s.queueCardPreviews(r.Context(), cardID)
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// normalizeAddresses turns the addresses of a request into cache keys. A card has at most
// maxCardPreviews previews, so a request never has more addresses to dismiss.
func normalizeAddresses(rawURLs []string) ([]string, error) {
	if len(rawURLs) > maxCardPreviews {
		return nil, badRequest("a card has at most 3 link previews")
	}
	addresses := make([]string, len(rawURLs))
	for i, raw := range rawURLs {
		address, err := linkpreview.Normalize(raw)
		if err != nil {
			return nil, badRequest("url must be an http or https address")
		}
		addresses[i] = address
	}
	return addresses, nil
}

// recordDismissals stores the dismissals of a card. Call it in the card's board transaction,
// followed by refreshCardLinks.
func recordDismissals(ctx context.Context, tx pgx.Tx, cardID string, addresses []string) error {
	if len(addresses) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO card_preview_dismissals (card_id, url) SELECT $1, unnest($2::text[]) ON CONFLICT DO NOTHING`, cardID, addresses)
	if err != nil {
		return err
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM card_preview_dismissals WHERE card_id = $1`, cardID).Scan(&count); err != nil {
		return err
	}
	if count > maxDismissedPreviews {
		return badRequest("too many removed link previews on this card; show them again first")
	}
	return nil
}

// deleteUnusedLinkPreviews deletes the cached previews of the addresses that no card of the board
// links to any more, and returns the keys of their files, which the caller removes after the
// commit.
func deleteUnusedLinkPreviews(ctx context.Context, tx pgx.Tx, boardID string, addresses []string) ([]string, error) {
	if len(addresses) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx,
		`DELETE FROM link_previews p WHERE p.board_id = $1 AND p.url = ANY($2)
		   AND NOT EXISTS (SELECT 1 FROM cards c WHERE c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url])
		 RETURNING coalesce(p.image_key, ''), coalesce(p.favicon_key, '')`, boardID, addresses)
	if err != nil {
		return nil, err
	}
	return collectFileKeys(rows)
}
