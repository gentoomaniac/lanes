package api

import (
	"context"
	"errors"
	mathrand "math/rand/v2"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Board slugs and card numbers: see "Card numbers and board slugs" in docs/design.md.

// currentSlugSQL is the board's slug as a column of a query on boards b; a board made by a
// test's bare INSERT has none.
const currentSlugSQL = `coalesce((SELECT slug FROM board_slugs WHERE board_id = b.id AND is_current), '')`

// cardRefSQL is the reference of the card with the alias, LT-42, as a column of a query.
func cardRefSQL(card string) string {
	return `coalesce((SELECT slug || '-' || ` + card + `.number FROM board_slugs WHERE board_id = ` + card + `.board_id AND is_current), '')`
}

// maxSlugAliases is how many old slugs a board keeps; at the cap its owner drops one before the
// next rename.
const maxSlugAliases = 10

var slugPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,9}$`)

var (
	errSlugTaken          = newError(http.StatusConflict, "that slug is taken")
	errTooManySlugAliases = badRequest("the board has the most old slugs it may keep: drop one first")
	errTooManySlugRenames = newError(http.StatusTooManyRequests, "too many slugs tried, try again later")
)

// normalizeSlug validates a slug as typed and returns it in the case it is stored in.
func normalizeSlug(slug string) (string, error) {
	slug = strings.TrimSpace(slug)
	if !slugPattern.MatchString(slug) {
		return "", badRequest("a slug has 2 to 10 letters and digits and starts with a letter")
	}
	return strings.ToUpper(slug), nil
}

// claimBoardSlug gives the new board the first free slug of its title's suggestion; see
// claim_board_slug in migration 00046 for why the database does it.
func claimBoardSlug(ctx context.Context, tx pgx.Tx, boardID, title string) error {
	_, err := tx.Exec(ctx, `SELECT claim_board_slug($1::uuid, $2::text)`, boardID, title)
	return err
}

// takeCardNumber returns the next number of the board's cards. The caller holds the board lock,
// so numbers are handed out one by one, and they are never reused, also not after a hard delete.
func takeCardNumber(ctx context.Context, tx pgx.Tx, boardID string) (int, error) {
	var number int
	err := tx.QueryRow(ctx,
		`UPDATE boards SET next_card_number = next_card_number + 1 WHERE id = $1 RETURNING next_card_number - 1`,
		boardID).Scan(&number)
	return number, err
}

// randomSlugTitle is a title of five random letters, whose suggestion is those letters: the slug
// of a board made over the slug budget, which tells nothing about what is taken.
func randomSlugTitle() string {
	letters := make([]string, 5)
	for i := range letters {
		letters[i] = string(rune('A' + mathrand.IntN(26)))
	}
	return strings.Join(letters, " ")
}

// renameBoardSlug makes slug the board's current one. The old one stays an alias; renaming back
// to an alias swaps the two. The caller holds the board lock. A slug of another board, or one
// reserved by a deleted board, is a 409; two renames to the same slug hold different board
// locks, so the unique violation of the insert is mapped to 409 as well.
func renameBoardSlug(ctx context.Context, tx pgx.Tx, boardID, actorID, slug string) error {
	var current string
	if err := tx.QueryRow(ctx, `SELECT slug FROM board_slugs WHERE board_id = $1 AND is_current`, boardID).Scan(&current); err != nil {
		return err
	}
	if slug == current {
		return nil
	}
	var holder *string
	err := tx.QueryRow(ctx, `SELECT board_id::text FROM board_slugs WHERE slug = $1`, slug).Scan(&holder)
	isKnown := !errors.Is(err, pgx.ErrNoRows)
	if err != nil && isKnown {
		return err
	}
	switch {
	case isKnown && (holder == nil || *holder != boardID):
		return errSlugTaken
	case isKnown:
		// An alias of this board: the two swap places. The unique index allows one current slug,
		// and is checked row by row, so the old one goes first.
		if _, err = tx.Exec(ctx, `UPDATE board_slugs SET is_current = false WHERE slug = $1`, current); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE board_slugs SET is_current = true WHERE slug = $1`, slug)
	default:
		var aliases int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM board_slugs WHERE board_id = $1 AND NOT is_current`, boardID).Scan(&aliases); err != nil {
			return err
		}
		if aliases >= maxSlugAliases {
			return errTooManySlugAliases
		}
		if _, err = tx.Exec(ctx, `UPDATE board_slugs SET is_current = false WHERE slug = $1`, current); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO board_slugs (slug, board_id) VALUES ($1, $2)`, slug, boardID)
	}
	if isUniqueViolation(err) {
		return errSlugTaken
	}
	if err != nil {
		return err
	}
	return recordActivity(ctx, tx, activityEntry{
		BoardID: &boardID, ActorID: actorID, Kind: activityBoardSlugChanged, Data: map[string]any{"from": current, "to": slug},
	})
}

// boardSlugAliases returns the board's old slugs in alphabetical order.
func boardSlugAliases(ctx context.Context, db querier, boardID string) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT slug FROM board_slugs WHERE board_id = $1 AND NOT is_current ORDER BY slug`, boardID)
	if err != nil {
		return nil, err
	}
	aliases, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if aliases == nil {
		aliases = []string{}
	}
	return aliases, err
}

// dropBoardSlugAlias frees an old slug of the board, which makes room for another rename. The
// current slug cannot be dropped.
func (s *Server) dropBoardSlugAlias(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleOwner); err != nil {
		return err
	}
	slug := strings.ToUpper(r.PathValue("slug"))
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		dropped, err := tx.Exec(r.Context(), `DELETE FROM board_slugs WHERE slug = $1 AND board_id = $2 AND NOT is_current`, slug, boardID)
		if err != nil {
			return err
		}
		if dropped.RowsAffected() == 0 {
			return errNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// reservedSlug is a slug whose board was deleted; nobody else can take it until an admin
// releases it.
type reservedSlug struct {
	Slug string `json:"slug"`
}

// listReservedSlugs shows an admin the slugs of deleted boards, to release them.
func (s *Server) listReservedSlugs(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	rows, err := s.db.Query(r.Context(), `SELECT slug FROM board_slugs WHERE board_id IS NULL ORDER BY slug`)
	if err != nil {
		return err
	}
	slugs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reservedSlug])
	if err != nil {
		return err
	}
	if slugs == nil {
		slugs = []reservedSlug{}
	}
	writeJSON(w, http.StatusOK, slugs)
	return nil
}

// releaseReservedSlug frees the slug of a deleted board, against squatting. A slug of a live
// board is not the admin's to take away.
func (s *Server) releaseReservedSlug(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	slug := strings.ToUpper(r.PathValue("slug"))
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		// A freed name can be taken by a board the person owns, which stays theirs.
		if err := s.requireLocalAdminTx(r, tx, me, "release a board name"); err != nil {
			return err
		}
		released, err := tx.Exec(r.Context(), `DELETE FROM board_slugs WHERE slug = $1 AND board_id IS NULL`, slug)
		if err != nil {
			return err
		}
		if released.RowsAffected() == 0 {
			return errNotFound
		}
		return recordAudit(r.Context(), tx, auditEntry{Kind: auditBoardSlugReleased, TargetType: "board_slug", TargetID: slug})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
