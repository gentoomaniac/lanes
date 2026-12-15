package api

import (
	"context"
	"encoding/json"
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
	ActorID                                string
	Kind                                   string
	Data                                   any
	// Direct are the users the activity is about (added to a card, mentioned): they are
	// notified whether or not they watch anything.
	Direct []string
}

// watcherKinds are the kinds that also notify the watchers of the card, its list and its board.
// The other kinds notify the direct recipients only.
var watcherKinds = map[string]bool{
	"card_created": true, "list_created": true, "comment_added": true, "card_moved": true,
	"card_due_changed": true, "card_description_changed": true, "checklist_item_done": true,
	"attachment_added": true, "card_archived": true, "card_restored": true,
}

// canReadSQL is true when the user in `user` can still read what the activity row `a` is
// about: its chat message's channel, else its board, else its team. It decides at fan-out time
// and again when notifications are listed, so a user who lost access neither gets nor sees
// them. Deactivated users read nothing.
func canReadSQL(user string) string {
	return `(EXISTS (SELECT 1 FROM users u WHERE u.id = ` + user + ` AND NOT u.deactivated) AND CASE
	  WHEN a.chat_message_id IS NOT NULL THEN EXISTS (
	    SELECT 1 FROM chat_messages m JOIN chat_channels ch ON ch.id = m.channel_id
	    LEFT JOIN boards b ON b.id = ch.board_id
	    WHERE m.id = a.chat_message_id AND (
	      EXISTS (SELECT 1 FROM team_members tm WHERE tm.user_id = ` + user + `
	              AND tm.team_id = coalesce(ch.team_id, CASE WHEN b.visibility = 'team' THEN b.team_id END))
	      OR EXISTS (SELECT 1 FROM board_members bm WHERE bm.board_id = ch.board_id AND bm.user_id = ` + user + `)))
	  WHEN a.board_id IS NOT NULL THEN EXISTS (
	    SELECT 1 FROM boards b WHERE b.id = a.board_id AND (b.visibility = 'public'
	      OR EXISTS (SELECT 1 FROM board_members bm WHERE bm.board_id = b.id AND bm.user_id = ` + user + `)
	      OR (b.visibility = 'team' AND EXISTS (SELECT 1 FROM team_members tm
	                                            WHERE tm.team_id = b.team_id AND tm.user_id = ` + user + `))))
	  ELSE EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = a.team_id AND tm.user_id = ` + user + `)
	END)`
}

// notifyOnCommitSQL is a SELECT over the rows (id, user_id) of a CTE named inserted.
const notifyOnCommitSQL = `SELECT pg_notify('` + notificationChannel + `',
	                  json_build_object('user_id', user_id, 'notification_id', id)::text)
	 FROM inserted`

// recordActivity writes the activity row and, in the same statement, the notifications for the
// direct recipients and, for watcherKinds, the watchers of the card, its list and its board.
// Never the actor, and only users who can read the object. Every recipient gets a pg_notify
// that is delivered on commit.
func recordActivity(ctx context.Context, tx pgx.Tx, e activityEntry) error {
	data, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	direct := slices.Compact(slices.Sorted(slices.Values(e.Direct)))
	if direct == nil {
		direct = []string{}
	}
	_, err = tx.Exec(ctx,
		`WITH a AS (
		   INSERT INTO activity (board_id, team_id, card_id, chat_message_id, user_id, kind, data)
		   VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id, board_id, team_id, card_id, chat_message_id, user_id
		 ), recipients AS (
		   SELECT d.user_id FROM unnest($8::uuid[]) AS d(user_id)
		   UNION
		   SELECT w.user_id FROM a JOIN watches w ON $9 AND (
		        (w.object_kind = 'board' AND w.object_id = a.board_id)
		     OR (w.object_kind = 'card' AND w.object_id = a.card_id)
		     OR (w.object_kind = 'list' AND w.object_id = (SELECT list_id FROM cards WHERE id = a.card_id)))
		 ), inserted AS (
		   INSERT INTO notifications (user_id, activity_id)
		   SELECT r.user_id, a.id FROM a CROSS JOIN recipients r
		   WHERE r.user_id <> a.user_id AND `+canReadSQL("r.user_id")+`
		   RETURNING id, user_id
		 )
		 `+notifyOnCommitSQL,
		e.BoardID, e.TeamID, e.CardID, e.ChatMessageID, e.ActorID, e.Kind, data, direct, watcherKinds[e.Kind])
	return err
}

// mentionedUserIDs are the people a message body mentions with @user:<id>.
func mentionedUserIDs(body string) []string {
	return refIDs(userRefPattern, body)
}
