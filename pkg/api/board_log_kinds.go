package api

import (
	"fmt"
	"slices"
	"strings"
)

// The board log is the part of a board's activity that is about its structure: lists, people,
// cards that come and go, the board's own settings, labels and automation (see "Board log" in
// docs/design.md). This file says which kinds are in it and who may read which rows.

// boardLogGroups are the filters of the log: each group and the kinds it shows. A kind is in
// one group.
var boardLogGroups = map[string][]activityKind{
	"lists": {
		activityListCreated, activityListRenamed, activityListArchived, activityListRestored,
		activityListDoneChanged, activityListMoved, activityListDeleted,
	},
	"people": {
		activityBoardMemberAdded, activityBoardMemberRemoved, activityBoardMemberRoleChanged,
		activityBoardTeamAdded, activityBoardTeamRoleChanged, activityBoardTeamRemoved,
	},
	"cards": {
		activityCardCreated, activityCardAddedFromInbox, activityCardArchived, activityCardRestored,
		activityCardDeleted, activityCardMovedBoard, activityCardLeftBoard,
	},
	"board": {
		activityBoardRenamed, activityBoardVisibilityChanged, activityBoardActivityVisibilityChanged,
		activityBoardArchived, activityBoardRestored, activityBoardSlugChanged, activityBoardThemeChanged,
		activityBoardTransferred, activityBoardCreatedFromTemplate, activityBoardImported,
		activityAdminJoined, activityAdminTransferred, activityAdminVisibility,
	},
	"labels":     {activityLabelCreated, activityLabelChanged, activityLabelDeleted},
	"automation": {activityAutomationChanged},
}

// boardLogKinds are the kinds of every group, sorted.
var boardLogKinds = func() []activityKind {
	var kinds []activityKind
	for _, group := range boardLogGroups {
		kinds = append(kinds, group...)
	}
	slices.Sort(kinds)
	return kinds
}()

// kindsOutOfTheLog are the declared kinds the log does not show, with the reason. A new kind has
// to be in a group or here.
var kindsOutOfTheLog = map[activityKind]string{
	activityAttachmentAdded:        "a detail of a card, in the card's feed",
	activityAutomationRan:          "a run of a rule, in the feed of the card it ran for",
	activityCardDescriptionChanged: "a detail of a card, in the card's feed",
	activityCardDueChanged:         "a detail of a card, in the card's feed",
	activityCardDueSoon:            "a reminder to a person",
	activityCardMemberAdded:        "a detail of a card, in the card's feed",
	activityCardMoved:              "a move within the board is not a change of the board",
	activityChatMentioned:          "belongs to the chat",
	activityChatMessage:            "belongs to the chat",
	activityChecklistItemDone:      "a detail of a card, in the card's feed",
	activityCommentAdded:           "a comment is read with its card",
	activityTeamMemberAdded:        "a row of the team, not of a board",
}

// boardMemberOnlyKinds are the log kinds that hold what the board no longer shows (the title of
// a deleted card, list or label) or who lost a place on it. Members read them, readers who are
// not members (instance and world boards, a former member included) never do, whatever the
// board's activity setting says.
var boardMemberOnlyKinds = []activityKind{
	activityCardDeleted, activityListDeleted, activityLabelDeleted,
	activityBoardMemberRemoved, activityBoardMemberRoleChanged,
	activityBoardTeamAdded, activityBoardTeamRoleChanged, activityBoardTeamRemoved,
}

// kindsSQL is the kinds as a SQL list of literals, sorted.
func kindsSQL(kinds []activityKind) string {
	quoted := make([]string, len(kinds))
	for i, kind := range kinds {
		quoted[i] = kind.sql()
	}
	slices.Sort(quoted)
	return strings.Join(quoted, ", ")
}

// kindsAddressedToAPerson are the log kinds that notify the person they are about, which reach
// them whatever the setting says: someone added to a board, the new owner of a board.
var kindsAddressedToAPerson = []activityKind{activityBoardMemberAdded, activityBoardTransferred}

// settingGatedKindsSQL are the kinds the board's activity setting hides from the roles it
// excludes: the changes (changeKindsSQL) and the log's kinds, but not those addressed to a person.
var settingGatedKindsSQL = func() string {
	kinds := slices.Clone(changeKinds)
	for _, kind := range boardLogKinds {
		if !slices.Contains(kindsAddressedToAPerson, kind) && !slices.Contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	return kindsSQL(kinds)
}()

// logRowShownSQL is true for the activity row `a` when its kind is not one that the board's
// activity setting hides, or when the setting shows (an SQL condition, from activityShownSQL or
// activityLevelShownSQL) the changes to the viewer.
func logRowShownSQL(settingShows string) string {
	return `(a.kind NOT IN (` + settingGatedKindsSQL + `) OR ` + settingShows + `)`
}

// memberOnlyRowsSQL is true when a viewer with the access level `level` (an SQL expression) may
// see the activity row `a`, as far as boardMemberOnlyKinds goes: only members read those.
func memberOnlyRowsSQL(level string) string {
	return fmt.Sprintf(`(a.kind NOT IN (%s) OR %s >= %d)`, kindsSQL(boardMemberOnlyKinds), level, roleViewer)
}
