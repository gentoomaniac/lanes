package trelloimport

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Target says where the imported board goes and who owns it: the team when there is one, else
// the importer (CreatedBy), who is the board's creator either way.
type Target struct {
	CreatedBy   string
	OwnerTeamID *string
	Visibility  string
	// SlugTitle is the title the board's slug is suggested from; empty takes the board's own.
	SlugTitle string
}

// Import writes the plan into tx, which the caller commits or rolls back: the board either
// arrives whole or not at all.
func Import(ctx context.Context, tx pgx.Tx, plan *Plan, target Target) error {
	var ownerUserID *string
	if target.OwnerTeamID == nil {
		ownerUserID = &target.CreatedBy
	}
	err := exec(ctx, tx,
		`INSERT INTO boards (id, title, owner_user_id, owner_team_id, created_by, visibility, background, show_covers)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		plan.BoardID, plan.Title, ownerUserID, target.OwnerTeamID, target.CreatedBy, target.Visibility, plan.Background, plan.ShowCovers)
	if err != nil {
		return err
	}
	slugTitle := plan.Title
	if target.SlugTitle != "" {
		slugTitle = target.SlugTitle
	}
	if err := exec(ctx, tx, `SELECT claim_board_slug($1::uuid, $2::text)`, plan.BoardID, slugTitle); err != nil {
		return err
	}
	for _, userID := range plan.BoardMemberIDs {
		// The people of the owning team edit anyway through it.
		err := exec(ctx, tx,
			`INSERT INTO board_members (board_id, user_id, role)
			 SELECT $1, $2, 'editor' WHERE NOT EXISTS (SELECT 1 FROM team_members WHERE team_id = $3 AND user_id = $2)`,
			plan.BoardID, userID, target.OwnerTeamID)
		if err != nil {
			return err
		}
	}
	if err := recordTrelloID(ctx, tx, plan.BoardID, "board", plan.BoardID, plan.TrelloID); err != nil {
		return err
	}
	if photo := plan.BackgroundPhoto; photo != nil {
		// The photo goes into the library of the board's owner, like an uploaded one.
		var photoID string
		err := tx.QueryRow(ctx,
			`INSERT INTO background_photos (owner_user_id, owner_team_id, filename, content_type, size_bytes, storage_key, uploaded_by)
			 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			ownerUserID, target.OwnerTeamID, photo.Name, photo.ContentType, photo.Size, photo.StorageKey, target.CreatedBy).Scan(&photoID)
		if err != nil {
			return err
		}
		if err := exec(ctx, tx, `UPDATE boards SET background = $2 WHERE id = $1`, plan.BoardID, "image:"+photoID); err != nil {
			return err
		}
	}
	for _, label := range plan.Labels {
		err := exec(ctx, tx, `INSERT INTO labels (id, board_id, name, color) VALUES ($1, $2, $3, $4)`,
			label.ID, plan.BoardID, label.Name, label.Color)
		if err != nil {
			return fmt.Errorf("import label %q: %w", label.Name, err)
		}
		if err := recordTrelloID(ctx, tx, plan.BoardID, "label", label.ID, label.TrelloID); err != nil {
			return err
		}
	}

	for _, list := range plan.Lists {
		var listID string
		err := tx.QueryRow(ctx, `INSERT INTO lists (board_id, title, position, archived) VALUES ($1, $2, $3, $4) RETURNING id`,
			plan.BoardID, list.Title, list.Position, list.Archived).Scan(&listID)
		if err != nil {
			return fmt.Errorf("import list %q: %w", list.Title, err)
		}
		if err := recordTrelloID(ctx, tx, plan.BoardID, "list", listID, list.TrelloID); err != nil {
			return err
		}
		for _, card := range list.Cards {
			if err := insertCard(ctx, tx, plan.BoardID, listID, target.CreatedBy, card); err != nil {
				return fmt.Errorf("import card %q: %w", card.Title, err)
			}
		}
	}

	err = exec(ctx, tx, `UPDATE boards SET next_card_number = (SELECT coalesce(max(number), 0) + 1 FROM cards WHERE board_id = $1) WHERE id = $1`,
		plan.BoardID)
	if err != nil {
		return err
	}
	activity, err := json.Marshal(map[string]any{"source": "trello", "summary": plan.Summary()})
	if err != nil {
		return err
	}
	err = exec(ctx, tx, `INSERT INTO activity (board_id, user_id, kind, data) VALUES ($1, $2, 'board_imported', $3)`,
		plan.BoardID, target.CreatedBy, activity)
	return err
}

func insertCard(ctx context.Context, tx pgx.Tx, boardID, listID, importerID string, card *PlannedCard) error {
	err := exec(ctx, tx,
		`INSERT INTO cards (id, list_id, board_id, number, title, description, position, due_at, due_complete, start_at, cover_color, archived, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		card.ID, listID, boardID, card.Number, card.Title, card.Description, card.Position, card.Due, card.DueComplete, card.Start,
		card.CoverColor, card.Archived, importerID)
	if err != nil {
		return err
	}
	if err := recordTrelloID(ctx, tx, boardID, "card", card.ID, card.TrelloID); err != nil {
		return err
	}
	for _, labelID := range card.LabelIDs {
		if err := exec(ctx, tx, `INSERT INTO card_labels (card_id, label_id) VALUES ($1, $2)`, card.ID, labelID); err != nil {
			return err
		}
	}
	for _, userID := range card.MemberIDs {
		if err := exec(ctx, tx, `INSERT INTO card_members (card_id, user_id) VALUES ($1, $2)`, card.ID, userID); err != nil {
			return err
		}
	}
	for _, checklist := range card.Checklists {
		var checklistID string
		err := tx.QueryRow(ctx, `INSERT INTO checklists (card_id, title, position) VALUES ($1, $2, $3) RETURNING id`,
			card.ID, checklist.Title, checklist.Position).Scan(&checklistID)
		if err != nil {
			return err
		}
		if err := recordTrelloID(ctx, tx, boardID, "checklist", checklistID, checklist.TrelloID); err != nil {
			return err
		}
		for _, item := range checklist.Items {
			err := exec(ctx, tx, `INSERT INTO checklist_items (checklist_id, text, done, position) VALUES ($1, $2, $3, $4)`,
				checklistID, item.Text, item.Done, item.Position)
			if err != nil {
				return err
			}
		}
	}
	for _, file := range card.Files {
		err := exec(ctx, tx,
			`INSERT INTO attachments (board_id, card_id, filename, content_type, size_bytes, storage_key, uploaded_by)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			boardID, card.ID, file.Name, file.ContentType, file.Size, file.StorageKey, importerID)
		if err != nil {
			return err
		}
	}
	for _, comment := range card.Comments {
		var commentID string
		err := tx.QueryRow(ctx, `INSERT INTO comments (card_id, user_id, body, created_at) VALUES ($1, $2, $3, $4) RETURNING id`,
			card.ID, comment.UserID, comment.Body, comment.CreatedAt).Scan(&commentID)
		if err != nil {
			return err
		}
		if err := recordTrelloID(ctx, tx, boardID, "comment", commentID, comment.TrelloID); err != nil {
			return err
		}
	}
	return nil
}

// maxTrelloIDBytes cuts ids of an export, which are 24 characters in real ones.
const maxTrelloIDBytes = 64

// recordTrelloID remembers which Trello object a Lanes object came from, so that a later import
// recognises the board and a future sync can update instead of duplicating. Objects without an id
// (older exports) are not recorded.
func recordTrelloID(ctx context.Context, tx pgx.Tx, boardID, kind, lanesID, trelloID string) error {
	if trelloID == "" {
		return nil
	}
	// Two objects of one kind with the same id (comments of an odd export) keep the first.
	return exec(ctx, tx,
		`INSERT INTO trello_objects (board_id, kind, lanes_id, trello_id) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		boardID, kind, lanesID, clip(trelloID, maxTrelloIDBytes))
}

func exec(ctx context.Context, tx pgx.Tx, sql string, args ...any) error {
	_, err := tx.Exec(ctx, sql, args...)
	return err
}
