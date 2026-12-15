package trelloimport

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Target says where the imported board goes and who owns it.
type Target struct {
	OwnerID    string
	TeamID     *string
	Visibility string
}

// Import writes the plan into tx, which the caller commits or rolls back: the board either
// arrives whole or not at all.
func Import(ctx context.Context, tx pgx.Tx, plan *Plan, target Target) error {
	err := exec(ctx, tx, `INSERT INTO boards (id, title, team_id, owner_id, visibility, background) VALUES ($1, $2, $3, $4, $5, $6)`,
		plan.BoardID, plan.Title, target.TeamID, target.OwnerID, target.Visibility, plan.Background)
	if err != nil {
		return err
	}
	if err := exec(ctx, tx, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'admin')`, plan.BoardID, target.OwnerID); err != nil {
		return err
	}
	for _, userID := range plan.BoardMemberIDs {
		if err := exec(ctx, tx, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'member')`, plan.BoardID, userID); err != nil {
			return err
		}
	}
	for _, label := range plan.Labels {
		err := exec(ctx, tx, `INSERT INTO labels (id, board_id, name, color) VALUES ($1, $2, $3, $4)`,
			label.ID, plan.BoardID, label.Name, label.Color)
		if err != nil {
			return fmt.Errorf("import label %q: %w", label.Name, err)
		}
	}

	for _, list := range plan.Lists {
		var listID string
		err := tx.QueryRow(ctx, `INSERT INTO lists (board_id, title, position, archived) VALUES ($1, $2, $3, $4) RETURNING id`,
			plan.BoardID, list.Title, list.Position, list.Archived).Scan(&listID)
		if err != nil {
			return fmt.Errorf("import list %q: %w", list.Title, err)
		}
		for _, card := range list.Cards {
			if err := insertCard(ctx, tx, plan.BoardID, listID, target.OwnerID, card); err != nil {
				return fmt.Errorf("import card %q: %w", card.Title, err)
			}
		}
	}

	activity, err := json.Marshal(map[string]any{"source": "trello", "summary": plan.Summary()})
	if err != nil {
		return err
	}
	err = exec(ctx, tx, `INSERT INTO activity (board_id, user_id, kind, data) VALUES ($1, $2, 'board_imported', $3)`,
		plan.BoardID, target.OwnerID, activity)
	return err
}

func insertCard(ctx context.Context, tx pgx.Tx, boardID, listID, importerID string, card *PlannedCard) error {
	err := exec(ctx, tx,
		`INSERT INTO cards (id, list_id, board_id, title, description, position, due_at, due_complete, start_at, cover_color, archived, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		card.ID, listID, boardID, card.Title, card.Description, card.Position, card.Due, card.DueComplete, card.Start,
		card.CoverColor, card.Archived, importerID)
	if err != nil {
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
		for _, item := range checklist.Items {
			err := exec(ctx, tx, `INSERT INTO checklist_items (checklist_id, text, done, position) VALUES ($1, $2, $3, $4)`,
				checklistID, item.Text, item.Done, item.Position)
			if err != nil {
				return err
			}
		}
	}
	for _, comment := range card.Comments {
		err := exec(ctx, tx, `INSERT INTO comments (card_id, user_id, body, created_at) VALUES ($1, $2, $3, $4)`,
			card.ID, comment.UserID, comment.Body, comment.CreatedAt)
		if err != nil {
			return err
		}
	}
	return nil
}

func exec(ctx context.Context, tx pgx.Tx, sql string, args ...any) error {
	_, err := tx.Exec(ctx, sql, args...)
	return err
}
