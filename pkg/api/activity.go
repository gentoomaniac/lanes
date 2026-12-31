package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

// notificationChannel carries one payload per new notification, sent by the transaction that
// created it, so that it reaches the streams of the recipient only if the change is committed.
const notificationChannel = "notification_events"

// activityEntry is one thing that happened. Every mutation that can notify someone records one,
// in the transaction of the mutation.
type activityEntry struct {
	BoardID, TeamID, CardID, ChatMessageID *string
	// ActorID is the person who did it; empty for a change nobody made (the automation of a team
	// board, see "Team-owned automation" in docs/design.md): the row has no user then.
	ActorID string
	Kind    activityKind
	Data    any
	// Direct are the users the activity is about (added to a card, mentioned): they are
	// notified whether or not they watch anything.
	Direct []string
	// AllChatReaders adds every user who asked for all chat messages (browser_chat_messages) as
	// a recipient, except those in ExceptUsers (they got a mention of the same message).
	AllChatReaders bool
	ExceptUsers    []string
	// NoWatchers leaves the watchers of a watcherKind out: the entry is for the feeds only. A change
	// that many cards share (the clean-up of a list) would otherwise send each watcher a notice per
	// card.
	NoWatchers bool
}

// watcherKinds are the kinds that also notify the watchers of the card, its list and its board.
// The other kinds notify the direct recipients only.
var watcherKinds = map[activityKind]bool{
	activityCardCreated: true, activityListCreated: true, activityCommentAdded: true, activityCardMoved: true,
	activityCardDueChanged: true, activityCardDescriptionChanged: true, activityChecklistItemDone: true,
	activityAttachmentAdded: true, activityCardArchived: true, activityCardRestored: true, activityCardAddedFromInbox: true,
	activityCardMovedBoard: true,
}

// changeKinds are the kinds that are only a change someone made: what the board's activity
// setting hides from those it excludes (see also settingGatedKindsSQL). Comments are not among
// them, and neither are the kinds addressed to a person (mentions, added to a card, board or
// team, due reminders), which reach them whatever the setting says. A card that left the board
// is a change that notifies nobody.
var changeKinds = func() []activityKind {
	kinds := []activityKind{activityCardLeftBoard}
	for kind := range watcherKinds {
		if kind != activityCommentAdded {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}()

// changeKindsSQL is changeKinds as a SQL list of literals.
var changeKindsSQL = kindsSQL(changeKinds)

// activityShownSQL is true when the board's activity setting lets the user see its recorded
// changes; board and user are SQL expressions.
func activityShownSQL(board, user string) string {
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM boards ab WHERE ab.id = %s AND %s)`,
		board, activityLevelShownSQL("board_access_level(ab.id, "+user+")", "ab"))
}

// activityLevelShownSQL is true when a viewer with the access level `level` (an SQL expression)
// may see the recorded changes of the board with the table alias `board`: owners always, the
// other roles when the board's activity setting allows them.
func activityLevelShownSQL(level, board string) string {
	return fmt.Sprintf(`CASE %[1]s WHEN %[3]d THEN true WHEN %[4]d THEN %[2]s.activity_editors
	    WHEN %[5]d THEN %[2]s.activity_viewers WHEN %[6]d THEN %[2]s.activity_readers ELSE false END`,
		level, board, roleOwner, roleEditor, roleViewer, roleReader)
}

// canReadSQL is true when the user in `user` can still read what the activity row `a` is
// about: its chat message's channel, else its board, else its team. It decides at fan-out time
// and again when notifications are listed, so a user who lost access neither gets nor sees
// them. Deactivated users read nothing. The recorded changes of a board also need its activity
// setting to let the user see them (changeKindsSQL).
func canReadSQL(user string) string {
	return `(EXISTS (SELECT 1 FROM users u WHERE u.id = ` + user + ` AND NOT u.deactivated) AND CASE
	  WHEN a.chat_message_id IS NOT NULL THEN EXISTS (
	    SELECT 1 FROM chat_messages m JOIN chat_channels ch ON ch.id = m.channel_id
	    WHERE m.id = a.chat_message_id AND m.deleted_at IS NULL AND (
	      EXISTS (SELECT 1 FROM team_members tm WHERE tm.user_id = ` + user + ` AND tm.team_id = ch.team_id)
	      OR (ch.board_id IS NOT NULL AND ` + boardRoleAtLeastSQL("ch.board_id", user, roleViewer) + `)))
	  WHEN a.board_id IS NOT NULL THEN ` + boardRoleAtLeastSQL("a.board_id", user, roleReader) + `
	    AND ` + logRowShownSQL(activityShownSQL("a.board_id", user)) + `
	    AND ` + memberOnlyRowsSQL("board_access_level(a.board_id, "+user+")") + `
	  ELSE EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = a.team_id AND tm.user_id = ` + user + `)
	END)`
}

// notifyOnCommitSQL is a SELECT over the rows (id, user_id) of a CTE named inserted.
const notifyOnCommitSQL = `SELECT pg_notify('` + notificationChannel + `',
	                  json_build_object('user_id', user_id, 'notification_id', id)::text)
	 FROM inserted`

// recordActivity writes the activity row and, in the same statement, the notifications for the
// direct recipients and, for watcherKinds, the watchers of the card, its list and its board.
// Never the actor (if there is one), and only users who can read the object. Every recipient gets a pg_notify
// that is delivered on commit.
func recordActivity(ctx context.Context, tx pgx.Tx, e activityEntry) error {
	data, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	direct := uuidArray(e.Direct)
	except := uuidArray(e.ExceptUsers)
	_, err = tx.Exec(ctx,
		`WITH a AS (
		   INSERT INTO activity (board_id, team_id, card_id, chat_message_id, user_id, kind, data)
		   VALUES ($1, $2, $3, $4, nullif($5, '')::uuid, $6, $7) RETURNING id, board_id, team_id, card_id, chat_message_id, user_id, kind
		 ), recipients AS (
		   SELECT d.user_id FROM unnest($8::uuid[]) AS d(user_id)
		   UNION
		   SELECT w.user_id FROM a JOIN watches w ON $9 AND (
		        (w.object_kind = 'board' AND w.object_id = a.board_id)
		     OR (w.object_kind = 'card' AND w.object_id = a.card_id)
		     OR (w.object_kind = 'list' AND w.object_id = (SELECT list_id FROM cards WHERE id = a.card_id)))
		   UNION
		   SELECT id FROM users WHERE $10 AND browser_chat_messages
		 ), inserted AS (
		   INSERT INTO notifications (user_id, activity_id)
		   SELECT r.user_id, a.id FROM a CROSS JOIN recipients r
		   WHERE r.user_id IS DISTINCT FROM a.user_id AND r.user_id <> ALL($11::uuid[]) AND `+canReadSQL("r.user_id")+`
		   RETURNING id, user_id
		 )
		 `+notifyOnCommitSQL,
		e.BoardID, e.TeamID, e.CardID, e.ChatMessageID, e.ActorID, e.Kind, data, direct, watcherKinds[e.Kind] && !e.NoWatchers, e.AllChatReaders, except)
	return err
}

// uuidArray is the sorted, duplicate-free ids, never nil, so that pgx sends an empty array.
func uuidArray(ids []string) []string {
	sorted := slices.Compact(slices.Sorted(slices.Values(ids)))
	if sorted == nil {
		return []string{}
	}
	return sorted
}

// mentionedUserIDs are the people a message body mentions with @user:<id>.
func mentionedUserIDs(body string) []string {
	return refIDs(userRefPattern, body)
}
