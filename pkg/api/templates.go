package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Boards and cards are made from templates by copying rows; see "Templates" in docs/design.md.

// idPairs are the ids of copied rows: Old[i] was copied to New[i]. Both are sent as arrays, so
// that one statement copies every row that refers to them.
type idPairs struct{ Old, New []string }

// copyRows runs a statement that inserts copies of rows with new ids and returns the pairs of
// old and new id, in one round trip: the SELECT of the statement's last CTE.
func copyRows(ctx context.Context, tx pgx.Tx, query string, args ...any) (idPairs, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return idPairs{}, err
	}
	defer rows.Close()
	var pairs idPairs
	for rows.Next() {
		var oldID, newID string
		if err := rows.Scan(&oldID, &newID); err != nil {
			return idPairs{}, err
		}
		pairs.Old = append(pairs.Old, oldID)
		pairs.New = append(pairs.New, newID)
	}
	return pairs, rows.Err()
}

// copyChecklists copies the checklists of the cards with their items, all items unchecked, to
// the cards they were copied to.
func copyChecklists(ctx context.Context, tx pgx.Tx, cards idPairs) error {
	checklists, err := copyRows(ctx, tx,
		`WITH src AS (
		   SELECT cl.id AS old_id, gen_random_uuid() AS new_id, m.new_id AS card_id, cl.title, cl.position
		   FROM checklists cl JOIN unnest($1::uuid[], $2::uuid[]) AS m(old_id, new_id) ON m.old_id = cl.card_id
		 ), ins AS (
		   INSERT INTO checklists (id, card_id, title, position) SELECT new_id, card_id, title, position FROM src
		 )
		 SELECT old_id, new_id FROM src`, cards.Old, cards.New)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO checklist_items (checklist_id, text, position)
		 SELECT m.new_id, ci.text, ci.position
		 FROM checklist_items ci JOIN unnest($1::uuid[], $2::uuid[]) AS m(old_id, new_id) ON m.old_id = ci.checklist_id`,
		checklists.Old, checklists.New)
	return err
}

// copyTemplateCard makes a card at the end of the list from a template card of the same board,
// see copyCardTo. It answers 400 for a card that is no open template of the board.
func copyTemplateCard(ctx context.Context, tx pgx.Tx, boardID, listID, templateID, title, creatorID string) (cardID, copiedTitle string, err error) {
	var isOpenTemplate bool
	err = tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM cards c JOIN lists l ON l.id = c.list_id
		                WHERE c.id = $1 AND c.board_id = $2 AND c.is_template AND NOT c.archived AND NOT l.archived)`,
		templateID, boardID).Scan(&isOpenTemplate)
	if err != nil {
		return "", "", err
	}
	if !isOpenTemplate {
		return "", "", badRequest("template_id must be a template card of this board")
	}
	return copyCardTo(ctx, tx, boardID, listID, placementBottom, templateID, title, creatorID)
}

// copyCardTo makes a card at the top or the end of the list from a card of the same board: its title
// (unless one is given), description, cover colour, marker, labels and unchecked checklists.
// Members, comments, attachments, dates and the template mark are not copied. The caller holds
// the board locked, has checked what may be copied, and refreshes the links of the new card.
func copyCardTo(ctx context.Context, tx pgx.Tx, boardID, listID, placement, sourceID, title, creatorID string) (cardID, copiedTitle string, err error) {
	var sourceTitle, description string
	var coverColor, marker *string
	err = tx.QueryRow(ctx, `SELECT title, description, cover_color, marker FROM cards WHERE id = $1 AND board_id = $2`, sourceID, boardID).
		Scan(&sourceTitle, &description, &coverColor, &marker)
	if err != nil {
		return "", "", err
	}
	if title == "" {
		title = sourceTitle
	}
	positionIn := nextPosition
	if placement == placementTop {
		positionIn = firstPosition
	}
	position, err := positionIn(ctx, tx, "cards", "list_id", listID)
	if err != nil {
		return "", "", err
	}
	number, err := takeCardNumber(ctx, tx, boardID)
	if err != nil {
		return "", "", err
	}
	err = tx.QueryRow(ctx,
		`INSERT INTO cards (list_id, board_id, number, title, description, cover_color, marker, position, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		listID, boardID, number, title, description, coverColor, marker, position, creatorID).Scan(&cardID)
	if err != nil {
		return "", "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO card_labels (card_id, label_id) SELECT $2, label_id FROM card_labels WHERE card_id = $1`,
		sourceID, cardID)
	if err != nil {
		return "", "", err
	}
	return cardID, title, copyChecklists(ctx, tx, idPairs{Old: []string{sourceID}, New: []string{cardID}})
}

// templateBoard is what a board made from a template takes over besides its parts.
type templateBoard struct {
	title, background string
	isTemplate        bool
}

func readTemplateBoard(ctx context.Context, tx pgx.Tx, boardID string) (templateBoard, error) {
	var template templateBoard
	err := tx.QueryRow(ctx, `SELECT title, background, is_template FROM boards WHERE id = $1`, boardID).
		Scan(&template.title, &template.background, &template.isTemplate)
	return template, err
}

// ownedPhotoOrDefault keeps the photo background of a template when the photo is in the library
// of the new board's owner, which patchBoard demands of every photo background, and falls back
// to the default background otherwise. The photo row is share-locked like there.
func ownedPhotoOrDefault(ctx context.Context, tx pgx.Tx, background string, ownerUserID, ownerTeamID *string) (string, error) {
	photoID, isPhoto := strings.CutPrefix(background, photoPrefix)
	if !isPhoto {
		return background, nil
	}
	photoID, err := parseID(photoID)
	if err != nil {
		return defaultBackground, nil
	}
	err = tx.QueryRow(ctx,
		`SELECT id::text FROM background_photos WHERE id = $1 AND (owner_user_id = $2 OR owner_team_id = $3) FOR SHARE`,
		photoID, ownerUserID, ownerTeamID).Scan(&photoID)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultBackground, nil
	}
	return photoPrefix + photoID, err
}

var errBoardCopyRunning = newError(http.StatusTooManyRequests, "another copy of a template board of yours is still running, wait for it to finish")

var errTooManyBoardCopies = newError(http.StatusTooManyRequests, "too many boards created from templates, try again later")

// errTemplateTooBig marks the refusal of a template over the copy budget. Unlike other refusals
// it keeps its start counted: measuring the template holds it FOR SHARE, so repeating the
// attempt would make its editors wait again and again.
var errTemplateTooBig = errors.New("template too big to copy")

// admitBoardCopy applies the limits of the copies of template boards (a copy writes for a long
// time, in one transaction) and returns the request with the deadline of the whole copy, which
// rolls it back. finish must be called with the handler's result when it is done. Only a start
// that got into the gate counts against the hourly limit, and it is given back when the server
// refused the request itself (a 4xx: not a template, too big, over a limit), so that refusals
// cannot use the hour up; a copy that failed for another reason, a timeout, stays counted.
func (s *Server) admitBoardCopy(r *http.Request, me *user) (admitted *http.Request, finish func(result error), err error) {
	leaveGate, err := s.boardCopies.enter(r.Context(), me.ID)
	if err != nil {
		return nil, nil, err
	}
	start, isAllowed, _ := s.boardCopyStarts.reserve(me.ID)
	if !isAllowed {
		leaveGate()
		return nil, nil, errTooManyBoardCopies
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.boardCopyDeadline)
	return r.WithContext(ctx), func(result error) {
		var refused *apiError
		if errors.As(result, &refused) && refused.status < http.StatusInternalServerError && !errors.Is(result, errTemplateTooBig) {
			s.boardCopyStarts.refund(start)
		}
		cancel()
		leaveGate()
	}, nil
}

var errTooManyCardCopies = newError(http.StatusTooManyRequests, "too many cards created from templates, try again later")

// requireTemplateFits answers 400 when copying the template would write more than the budgets of
// budgets.Counts allow: the counts per board and card alone permit a template of millions of rows.
func (s *Server) requireTemplateFits(ctx context.Context, tx pgx.Tx, templateID string) error {
	var rows, textBytes int
	err := tx.QueryRow(ctx,
		`WITH open AS (
		   SELECT c.id, octet_length(c.title) + octet_length(c.description) AS text_bytes
		   FROM cards c JOIN lists l ON l.id = c.list_id WHERE c.board_id = $1 AND NOT c.archived AND NOT l.archived
		 ), checklist_rows AS (
		   SELECT cl.id, octet_length(cl.title) AS text_bytes FROM checklists cl JOIN open ON open.id = cl.card_id
		 ), item_rows AS (
		   SELECT octet_length(ci.text) AS text_bytes FROM checklist_items ci JOIN checklist_rows cl ON cl.id = ci.checklist_id
		 )
		 SELECT (SELECT count(*) FROM open) + (SELECT count(*) FROM checklist_rows) + (SELECT count(*) FROM item_rows)
		        + (SELECT count(*) FROM card_labels cl JOIN open ON open.id = cl.card_id),
		        (SELECT coalesce(sum(text_bytes), 0) FROM open) + (SELECT coalesce(sum(text_bytes), 0) FROM checklist_rows)
		        + (SELECT coalesce(sum(text_bytes), 0) FROM item_rows)`, templateID).Scan(&rows, &textBytes)
	if err != nil {
		return err
	}
	if rows > s.budgets.TemplateRows || textBytes > s.budgets.TemplateTextBytes {
		return errors.Join(errTemplateTooBig, badRequest(fmt.Sprintf("the template is too big to copy: at most %d cards, checklists, items and labels on cards and %d bytes of text",
			s.budgets.TemplateRows, s.budgets.TemplateTextBytes)))
	}
	return nil
}

// copyTemplateBoard copies the template's labels, open lists and open cards (those not archived,
// in lists that are not archived) with their labels and unchecked checklists to the new board.
// Due and start dates only stay with keepDueDates; members, comments, attachments, links and
// chat are never copied. The new board starts empty, so only a template that is bigger than the
// budgets (they were lowered since) can exceed them: that is a 400 like any other create, and
// the caller's transaction rolls the copy back.
func (s *Server) copyTemplateBoard(ctx context.Context, tx pgx.Tx, templateID, boardID, creatorID string, keepDueDates bool) error {
	// Postgres keeps running a statement when the deadline of the request has closed the connection,
	// and holds the locks meanwhile; so each statement of the copy is bounded in the database too.
	_, err := tx.Exec(ctx, `SELECT set_config('statement_timeout', $1, true)`, strconv.FormatInt(s.boardCopyDeadline.Milliseconds(), 10))
	if err != nil {
		return err
	}
	if err := s.requireTemplateFits(ctx, tx, templateID); err != nil {
		return err
	}
	// count(*) - 1 is what exists "before the last one is added", which is what requireRoom compares.
	err = requireRoom(ctx, tx, "lists", s.budgets.ListsPerBoard,
		`SELECT count(*) - 1 FROM lists WHERE board_id = $1 AND NOT archived`, templateID)
	if err != nil {
		return err
	}
	err = requireRoom(ctx, tx, "labels", s.budgets.LabelsPerBoard, `SELECT count(*) - 1 FROM labels WHERE board_id = $1`, templateID)
	if err != nil {
		return err
	}
	err = requireRoom(ctx, tx, "open cards", s.budgets.OpenCardsPerBoard,
		`SELECT count(*) - 1 FROM cards c JOIN lists l ON l.id = c.list_id
		  WHERE c.board_id = $1 AND NOT c.archived AND NOT l.archived`, templateID)
	if err != nil {
		return err
	}

	labels, err := copyRows(ctx, tx,
		`WITH src AS (SELECT id AS old_id, gen_random_uuid() AS new_id, name, color FROM labels WHERE board_id = $1),
		 ins AS (INSERT INTO labels (id, board_id, name, color) SELECT new_id, $2, name, color FROM src)
		 SELECT old_id, new_id FROM src`, templateID, boardID)
	if err != nil {
		return err
	}
	lists, err := copyRows(ctx, tx,
		`WITH src AS (SELECT id AS old_id, gen_random_uuid() AS new_id, title, position, is_done
		              FROM lists WHERE board_id = $1 AND NOT archived),
		 ins AS (INSERT INTO lists (id, board_id, title, position, is_done) SELECT new_id, $2, title, position, is_done FROM src)
		 SELECT old_id, new_id FROM src`, templateID, boardID)
	if err != nil {
		return err
	}
	cards, err := copyRows(ctx, tx,
		`WITH src AS (
		   SELECT c.id AS old_id, gen_random_uuid() AS new_id, m.new_id AS list_id, c.title, c.description, c.position,
		          CASE WHEN $4 THEN c.due_at END AS due_at, CASE WHEN $4 THEN c.start_at END AS start_at,
		          c.cover_color, c.marker, c.is_template, c.link_urls,
		          row_number() OVER (ORDER BY l.position, c.position, c.id) AS number
		   FROM cards c JOIN lists l ON l.id = c.list_id
		        JOIN unnest($1::uuid[], $2::uuid[]) AS m(old_id, new_id) ON m.old_id = c.list_id
		   WHERE NOT c.archived
		 ), ins AS (
		   INSERT INTO cards (id, list_id, board_id, number, title, description, position, due_at, start_at, cover_color, marker, is_template, link_urls, created_by)
		   SELECT new_id, list_id, $3, number, title, description, position, due_at, start_at, cover_color, marker, is_template, link_urls, $5 FROM src
		 )
		 SELECT old_id, new_id FROM src`, lists.Old, lists.New, boardID, keepDueDates, creatorID)
	if err != nil {
		return err
	}
	// The new board has no other cards, so its counter continues after the copied ones.
	_, err = tx.Exec(ctx,
		`UPDATE boards SET next_card_number = (SELECT coalesce(max(number), 0) + 1 FROM cards WHERE board_id = $1) WHERE id = $1`,
		boardID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO card_labels (card_id, label_id)
		 SELECT cm.new_id, lm.new_id
		 FROM card_labels cl JOIN unnest($1::uuid[], $2::uuid[]) AS cm(old_id, new_id) ON cm.old_id = cl.card_id
		      JOIN unnest($3::uuid[], $4::uuid[]) AS lm(old_id, new_id) ON lm.old_id = cl.label_id`,
		cards.Old, cards.New, labels.Old, labels.New)
	if err != nil {
		return err
	}
	if err := copyChecklists(ctx, tx, cards); err != nil {
		return err
	}
	return pointCopiedRefsToCopies(ctx, tx, boardID, cards)
}

// pointCopiedRefsToCopies rewrites the #card:<id> references in the descriptions of the copied
// cards that name another copied card, so that the copy refers to itself and not to the template.
// References to other cards stay as they were.
func pointCopiedRefsToCopies(ctx context.Context, tx pgx.Tx, boardID string, cards idPairs) error {
	newIDOf := make(map[string]string, len(cards.Old))
	for i, oldID := range cards.Old {
		newIDOf[oldID] = cards.New[i]
	}
	rows, err := tx.Query(ctx, `SELECT id, description FROM cards WHERE board_id = $1 AND description LIKE '%#card:%'`, boardID)
	if err != nil {
		return err
	}
	type description struct{ cardID, text string }
	var withRefs []description
	for rows.Next() {
		var d description
		if err := rows.Scan(&d.cardID, &d.text); err != nil {
			return err
		}
		withRefs = append(withRefs, d)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range withRefs {
		rewritten := cardRefPattern.ReplaceAllStringFunc(d.text, func(token string) string {
			if newID, isCopied := newIDOf[strings.TrimPrefix(token, "#card:")]; isCopied {
				return "#card:" + newID
			}
			return token
		})
		if rewritten == d.text {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE cards SET description = $2 WHERE id = $1`, d.cardID, rewritten); err != nil {
			return err
		}
	}
	return nil
}
