package api

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// The clean-up of a list: cards that have been in the list for N days are archived with the rights
// of the person who saved it last. This file stores and shows the setting; see "List automation",
// "Clean-up after N days" in docs/design.md.

// The one condition and the one action there are; the table is open for more.
const (
	cleanupInList  = "in_list"
	cleanupArchive = "archive"

	// The range of the days a clean-up may wait.
	minCleanupDays = 1
	maxCleanupDays = 365
)

// listCleanup is the clean-up of a list and who saved it.
type listCleanup struct {
	Condition string           `json:"condition" enum:"in_list" doc:"in_list: the days count from when the card entered the list (created in it, moved, copied or restored into it)."`
	Days      int              `json:"days" doc:"Cards that have been in the list for more than this many days (periods of exactly 24 hours, 1 to 365) are archived."`
	Action    string           `json:"action" enum:"archive"`
	CreatedBy automationPerson `json:"created_by" doc:"The person who saved the clean-up first."`
	UpdatedBy automationPerson `json:"updated_by" doc:"The person who saved the clean-up last, whose rights it runs with."`
	SetBy     automationPerson `json:"set_by" doc:"Deprecated: the same as updated_by, and removed in a later release."`
	Paused    bool             `json:"paused" doc:"The clean-up does not run. On a personal board: its last saver is deactivated or can no longer edit the board, and saving it again makes the caller its owner. On a team board it is never paused for a person, only while it needs review (paused_reason needs_review)."`
	// PausedReason is only given to editors; everybody else sees the paused flag.
	PausedReason string `json:"paused_reason,omitempty" enum:"inactive,not_editor,needs_review" doc:"inactive: the last saver is deactivated. not_editor: they can no longer edit the board. needs_review: the clean-up was paused when the board became the team's; saving it starts it again."`
}

// listCleanupAnswer is what the clean-up routes answer with.
type listCleanupAnswer struct {
	Cleanup *listCleanup `json:"cleanup" doc:"The list's clean-up, null when it has none."`
}

type saveListCleanupRequest struct {
	Days      *int   `json:"days" doc:"1 to 365."`
	Condition string `json:"condition,omitempty" enum:"in_list" doc:"Optional; the only value is in_list."`
	Action    string `json:"action,omitempty" enum:"archive" doc:"Optional; the only value is archive."`
}

type listCleanupPreview struct {
	Count int `json:"count" doc:"How many open cards of the list a clean-up of the given days would archive now."`
}

// attachListCleanups sets the clean-up flags of the lists, which all belong to one board.
func attachListCleanups(ctx context.Context, db querier, lists []list) error {
	listIDs := make([]string, len(lists))
	for i, l := range lists {
		listIDs[i] = l.ID
	}
	rows, err := db.Query(ctx,
		`SELECT k.list_id, k.days, `+automationPausedSQL("k", "b", "u", "$2")+`
		 FROM list_cleanups k JOIN lists l ON l.id = k.list_id JOIN boards b ON b.id = l.board_id JOIN users u ON u.id = k.updated_by
		 WHERE k.list_id = ANY($1::uuid[])`, listIDs, int(roleEditor))
	if err != nil {
		return err
	}
	defer rows.Close()
	type flags struct {
		days     int
		isPaused bool
	}
	flagsOf := map[string]flags{}
	for rows.Next() {
		var listID string
		var f flags
		if err := rows.Scan(&listID, &f.days, &f.isPaused); err != nil {
			return err
		}
		flagsOf[listID] = f
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range lists {
		if f, hasCleanup := flagsOf[lists[i].ID]; hasCleanup {
			days := f.days
			lists[i].CleanupDays, lists[i].CleanupPaused = &days, f.isPaused
		}
	}
	return nil
}

// readListCleanup returns the clean-up of the list, nil when it has none.
func readListCleanup(ctx context.Context, db querier, boardID, listID string) (*listCleanup, error) {
	var cleanup listCleanup
	var isDeactivated, isNotEditor, isTeamOwned, needsReview bool
	err := db.QueryRow(ctx,
		`SELECT k.condition, k.days, k.action, u.id, u.name, u.avatar_color, `+avatarURLColumn("u.")+`, u.is_bot, u.deactivated,
		        board_access_level($2, k.updated_by) < $3, c.id, c.name, c.avatar_color, `+avatarURLColumn("c.")+`, c.is_bot,
		        b.owner_team_id IS NOT NULL, k.needs_review
		 FROM list_cleanups k JOIN boards b ON b.id = $2 JOIN users u ON u.id = k.updated_by JOIN users c ON c.id = k.created_by
		 WHERE k.list_id = $1`, listID, boardID, int(roleEditor)).
		Scan(&cleanup.Condition, &cleanup.Days, &cleanup.Action, &cleanup.UpdatedBy.ID, &cleanup.UpdatedBy.Name, &cleanup.UpdatedBy.AvatarColor,
			&cleanup.UpdatedBy.AvatarURL, &cleanup.UpdatedBy.Bot, &isDeactivated, &isNotEditor,
			&cleanup.CreatedBy.ID, &cleanup.CreatedBy.Name, &cleanup.CreatedBy.AvatarColor, &cleanup.CreatedBy.AvatarURL, &cleanup.CreatedBy.Bot, &isTeamOwned, &needsReview)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cleanup.SetBy = cleanup.UpdatedBy
	cleanup.PausedReason = pausedReason(isTeamOwned, needsReview, isDeactivated, isNotEditor)
	cleanup.Paused = cleanup.PausedReason != ""
	return &cleanup, nil
}

// copyListCleanups copies the clean-ups of the template's open lists to the new board as the
// person who makes the board, whose rights they run with. A bot that makes the board gets none,
// because a bot cannot save a clean-up (it would outlive its token). The limits are not checked:
// they are about saving. It runs after the cards are copied, which start their clock at the copy.
func copyListCleanups(ctx context.Context, tx pgx.Tx, creatorID string, lists idPairs) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO list_cleanups (list_id, created_by, updated_by, condition, days, action)
		 SELECT lm.new_id, $3, $3, k.condition, k.days, k.action
		 FROM list_cleanups k JOIN unnest($1::uuid[], $2::uuid[]) AS lm(old_id, new_id) ON lm.old_id = k.list_id
		 WHERE NOT EXISTS (SELECT 1 FROM users WHERE id = $3 AND is_bot)`, lists.Old, lists.New, creatorID)
	return err
}
