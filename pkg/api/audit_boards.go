package api

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Kinds of the audit log about boards and teams. The title and background of a board are not
// audited, they are content rather than settings, and neither are cards.
const (
	auditBoardVisibility         = "board.visibility_changed"
	auditBoardActivityVisibility = "board.activity_visibility_changed"
	auditBoardLinkPreviews       = "board.link_previews_changed"
	auditBoardArchived           = "board.archived"
	auditBoardRestored           = "board.restored"
	auditBoardTransferred        = "board.transferred"
	auditAutomationSaved         = "board.automation_saved"
	auditAutomationRemoved       = "board.automation_removed"
	auditBoardDeleted            = "board.deleted"
	auditBoardAdminJoined        = "board.admin_joined"
	auditBoardSlugReleased       = "board.slug_released"
	auditBoardMemberAdded        = "board.member_added"
	auditBoardMemberRole         = "board.member_role_changed"
	auditBoardMemberRemoved      = "board.member_removed"
	auditBoardTeamAdded          = "board.team_added"
	auditBoardTeamRole           = "board.team_role_changed"
	auditBoardTeamRemoved        = "board.team_removed"
	auditTeamCreated             = "team.created"
	auditTeamUpdated             = "team.updated"
	auditTeamDeleted             = "team.deleted"
	auditTeamMemberAdded         = "team.member_added"
	auditTeamMemberRole          = "team.member_role_changed"
	auditTeamMemberRemoved       = "team.member_removed"
)

const (
	auditTargetBoard = "board"
	auditTargetTeam  = "team"
)

// boardSettings are the settings of a board that the audit log keeps track of.
type boardSettings struct {
	Visibility string
	Archived   bool
	// LinkPreviews is whether the board's cards get link previews.
	LinkPreviews bool
	// Activity is who sees the board's recorded changes, see activityVisibility.
	Activity activityVisibility
}

func readBoardSettings(ctx context.Context, q querier, boardID string) (boardSettings, error) {
	var settings boardSettings
	err := q.QueryRow(ctx, `SELECT visibility, archived, link_previews_enabled, activity_editors, activity_viewers, activity_readers FROM boards WHERE id = $1`, boardID).
		Scan(&settings.Visibility, &settings.Archived, &settings.LinkPreviews, &settings.Activity.Editors, &settings.Activity.Viewers, &settings.Activity.Readers)
	return settings, err
}

// recordBoardSettingChanges compares the settings the board had before the change with those it
// has now, in the same transaction, and records what differs. asAdmin marks a change made
// through the admin boards panel.
func recordBoardSettingChanges(ctx context.Context, tx pgx.Tx, boardID string, before boardSettings, asAdmin bool) error {
	after, err := readBoardSettings(ctx, tx, boardID)
	if err != nil {
		return err
	}
	record := func(kind string, details map[string]any) error {
		details["as_admin"] = asAdmin
		return recordAudit(ctx, tx, auditEntry{Kind: kind, TargetType: auditTargetBoard, TargetID: boardID, Details: details})
	}
	if after.Visibility != before.Visibility {
		if err := record(auditBoardVisibility, auditChange(before.Visibility, after.Visibility)); err != nil {
			return err
		}
	}
	if after.Activity != before.Activity {
		if err := record(auditBoardActivityVisibility, auditChange(before.Activity, after.Activity)); err != nil {
			return err
		}
	}
	if after.LinkPreviews != before.LinkPreviews {
		if err := record(auditBoardLinkPreviews, auditChange(before.LinkPreviews, after.LinkPreviews)); err != nil {
			return err
		}
	}
	switch {
	case after.Archived && !before.Archived:
		return record(auditBoardArchived, map[string]any{})
	case !after.Archived && before.Archived:
		return record(auditBoardRestored, map[string]any{})
	}
	return nil
}
