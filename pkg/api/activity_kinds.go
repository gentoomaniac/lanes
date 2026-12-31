package api

// activityKind is what an activity row records. The strings are stored in the database and sent
// to the clients (web/src/notifications/describe.ts and web/src/board/card/describeChange.ts
// describe them), so they never change.
type activityKind string

const (
	activityAdminJoined              activityKind = "admin_joined"      // an instance admin joined a board
	activityAdminTransferred         activityKind = "admin_transferred" // an instance admin changed a board's owner
	activityAdminVisibility          activityKind = "admin_visibility"  // an instance admin changed a board's visibility
	activityAttachmentAdded          activityKind = "attachment_added"
	activityAutomationChanged        activityKind = "automation_changed" // a rule or clean-up of a team board was saved or removed
	activityAutomationRan            activityKind = "automation_ran"     // the automation of a list ran for a card, see "List automation"
	activityBoardCreatedFromTemplate activityKind = "board_created_from_template"
	activityBoardImported            activityKind = "board_imported" // written by pkg/trelloimport, which spells it out
	activityBoardMemberAdded         activityKind = "board_member_added"
	activityBoardSlugChanged         activityKind = "board_slug_changed"
	activityBoardThemeChanged        activityKind = "board_theme_changed"
	activityBoardTransferred         activityKind = "board_transferred"     // the owner handed the board over
	activityCardAddedFromInbox       activityKind = "card_added_from_inbox" // a card was moved out of its owner's inbox into this board
	activityCardArchived             activityKind = "card_archived"
	activityCardCreated              activityKind = "card_created"
	activityCardDescriptionChanged   activityKind = "card_description_changed"
	activityCardDueChanged           activityKind = "card_due_changed"
	activityCardDueSoon              activityKind = "card_due_soon"   // written by the due reminder job, in SQL
	activityCardLeftBoard            activityKind = "card_left_board" // a card moved to another board: the entry of the board it left, see card_move_history.go
	activityCardMemberAdded          activityKind = "card_member_added"
	activityCardMoved                activityKind = "card_moved"
	activityCardMovedBoard           activityKind = "card_moved_board" // a card moved here from another board
	activityCardRestored             activityKind = "card_restored"
	activityChatMentioned            activityKind = "chat_mentioned"
	activityChatMessage              activityKind = "chat_message"
	activityChecklistItemDone        activityKind = "checklist_item_done"
	activityCommentAdded             activityKind = "comment_added"
	activityListCreated              activityKind = "list_created"
	activityTeamMemberAdded          activityKind = "team_member_added"
)

// sql is the kind as a SQL string literal, for queries that compare a.kind.
func (k activityKind) sql() string { return "'" + string(k) + "'" }
