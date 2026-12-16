package api

import (
	"context"
	"net/http"

	"github.com/gentoomaniac/lanes/pkg/emoji"
	"github.com/jackc/pgx/v5"
)

// maxReactionEmoji is how many different emoji one item holds, so that nobody can bury it in
// reactions.
const maxReactionEmoji = 20

// maxReactionUsers is how many of the people behind a reaction are named in a response; Count
// says how many there are in all. The list of an item with thousands of reactions, for each of
// the 50 comments of a page, would be as large as everybody who reacted.
const maxReactionUsers = 10

// reactionGroup is the people who reacted to an item with one emoji. Groups are in the order of
// their first reaction. Whoever may read the item sees the first maxReactionUsers names (in the
// order of their reactions), like those of comment authors.
type reactionGroup struct {
	Emoji string         `json:"emoji"`
	Count int            `json:"count"`
	Mine  bool           `json:"mine" doc:"Whether the caller reacted with it, also when they are not among users; false for logged-out visitors."`
	Users []reactionUser `json:"users" doc:"The first 10 people who reacted; count is the number of all."`
}

type reactionUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// The columns of the reactions table that name the item reacted to. They are the only values
// that are put into the SQL of this file.
const (
	onCard        = "card_id"
	onComment     = "comment_id"
	onChatMessage = "chat_message_id"
)

// readableSQL is, per item column, the condition that the reader ($2) can still read the item's
// board. reactionsOf applies it, so that a response that is built after its request's own check
// (a card or comment read right after the change) never names reactors to somebody whose access
// ended in between. For chat messages it is the channel read rule of channelsSQL, given the
// message's own channel: that expression must never be NULL, which would mean all channels.
var readableSQL = map[string]string{
	onCard: boardRoleAtLeastSQL("(SELECT board_id FROM cards WHERE id = r.card_id)", "$2::uuid", roleReader),
	onComment: boardRoleAtLeastSQL(`(SELECT c.board_id FROM comments co JOIN cards c ON c.id = co.card_id
	                                  WHERE co.id = r.comment_id)`, "$2::uuid", roleReader),
	onChatMessage: `EXISTS (SELECT 1 FROM (` +
		channelsSQL("$2::uuid", "SELECT channel_id FROM chat_messages WHERE id = r.chat_message_id") + `) readable)`,
}

// userIDOf is the id of the logged-in user, empty for a logged-out visitor.
func userIDOf(me *user) string {
	if me == nil {
		return ""
	}
	return me.ID
}

// reactionsOf returns the reactions of the items (the values of column) for the reader, indexed
// by item id; items without reactions are not in it. readerID is empty for logged-out visitors.
// The groups are made in SQL, so only the counts and the first maxReactionUsers names leave the
// database. Callers have checked that the reader may read the items, in the same transaction
// when the answer to a change is built.
func reactionsOf(ctx context.Context, db querier, column string, itemIDs []string, readerID string) (map[string][]reactionGroup, error) {
	var reader *string
	if readerID != "" {
		reader = &readerID
	}
	rows, err := db.Query(ctx,
		`SELECT r.`+column+`::text, r.emoji, count(*), coalesce(bool_or(r.user_id = $2::uuid), false),
		        (array_agg(r.user_id::text ORDER BY r.created_at, r.id))[1:$3::int],
		        (array_agg(u.name ORDER BY r.created_at, r.id))[1:$3::int]
		 FROM reactions r JOIN users u ON u.id = r.user_id
		 WHERE r.`+column+` = ANY($1::uuid[]) AND `+readableSQL[column]+`
		 GROUP BY r.`+column+`, r.emoji
		 ORDER BY r.`+column+`, min(r.created_at), r.emoji`, itemIDs, reader, maxReactionUsers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byItem := map[string][]reactionGroup{}
	for rows.Next() {
		var itemID string
		var group reactionGroup
		var userIDs, names []string
		if err := rows.Scan(&itemID, &group.Emoji, &group.Count, &group.Mine, &userIDs, &names); err != nil {
			return nil, err
		}
		for i := range userIDs {
			group.Users = append(group.Users, reactionUser{ID: userIDs[i], Name: names[i]})
		}
		byItem[itemID] = append(byItem[itemID], group)
	}
	return byItem, rows.Err()
}

// reactionsOfOne is reactionsOf for one item, an empty list when it has none (the JSON has [],
// never null).
func reactionsOfOne(ctx context.Context, db querier, column, itemID, readerID string) ([]reactionGroup, error) {
	byItem, err := reactionsOf(ctx, db, column, []string{itemID}, readerID)
	if err != nil {
		return nil, err
	}
	if groups := byItem[itemID]; groups != nil {
		return groups, nil
	}
	return []reactionGroup{}, nil
}

// fillReactions sets Reactions of each item to what reactionsOf says, [] for none. idOf and
// setReactions are how the item type names its id and holds its reactions.
func fillReactions[T any](ctx context.Context, db querier, column, readerID string, items []T, idOf func(*T) string, setReactions func(*T, []reactionGroup)) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = idOf(&items[i])
	}
	byItem, err := reactionsOf(ctx, db, column, ids, readerID)
	if err != nil {
		return err
	}
	for i := range items {
		groups := byItem[ids[i]]
		if groups == nil {
			groups = []reactionGroup{}
		}
		setReactions(&items[i], groups)
	}
	return nil
}

func (s *Server) registerReactionRoutes() {
	s.routeAuthed("PUT /api/cards/{id}/reactions/{emoji}", s.reactToCard(true))
	s.routeAuthed("DELETE /api/cards/{id}/reactions/{emoji}", s.reactToCard(false))
	s.routeAuthed("PUT /api/comments/{id}/reactions/{emoji}", s.reactToComment(true))
	s.routeAuthed("DELETE /api/comments/{id}/reactions/{emoji}", s.reactToComment(false))
	s.routeAuthed("PUT /api/chat/messages/{id}/reactions/{emoji}", s.reactToChatMessage(true))
	s.routeAuthed("DELETE /api/chat/messages/{id}/reactions/{emoji}", s.reactToChatMessage(false))
}

// reactionChange is one person adding or removing their reaction. How it is authorized, locked
// and announced depends on what is reacted to, which is why the handlers below fill it in.
type reactionChange struct {
	column string
	itemID string
	// lockItem locks the item's row with the arguments lockArgs, and fails with 404 when no row
	// matches: it is gone, may not be reacted to any more, or is no longer on the board that
	// the request was authorized on. It keeps the item from being deleted under the insert.
	lockItem string
	lockArgs []any
	adding   bool
	// run starts the transaction with the access of the request checked again inside it.
	run      func(fn func(tx pgx.Tx) error) error
	announce func(tx pgx.Tx) error
}

func (s *Server) reactToCard(adding bool) handler {
	return func(w http.ResponseWriter, r *http.Request, me *user) error {
		cardID, err := pathID(r, "id")
		if err != nil {
			return err
		}
		// Reacting needs the right to comment: editors.
		boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
		if err != nil {
			return err
		}
		return s.changeReaction(w, r, me, reactionChange{
			column: onCard, itemID: cardID, adding: adding,
			lockItem: `SELECT 1 FROM cards WHERE id = $1 AND board_id = $2 FOR UPDATE`, lockArgs: []any{cardID, boardID},
			run: func(fn func(tx pgx.Tx) error) error { return s.inBoardTx(r.Context(), boardID, fn) },
			announce: func(tx pgx.Tx) error {
				return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID})
			},
		})
	}
}

func (s *Server) reactToComment(adding bool) handler {
	return func(w http.ResponseWriter, r *http.Request, me *user) error {
		commentID, err := pathID(r, "id")
		if err != nil {
			return err
		}
		boardID, err := s.requireRoleFor(r.Context(), me, kindComment, commentID, roleEditor)
		if err != nil {
			return err
		}
		var cardID string
		if err := s.db.QueryRow(r.Context(), `SELECT card_id FROM comments WHERE id = $1`, commentID).Scan(&cardID); err != nil {
			return err
		}
		return s.changeReaction(w, r, me, reactionChange{
			column: onComment, itemID: commentID, adding: adding,
			lockItem: `SELECT 1 FROM comments co JOIN cards c ON c.id = co.card_id WHERE co.id = $1 AND c.board_id = $2 FOR UPDATE OF co`, lockArgs: []any{commentID, boardID},
			run: func(fn func(tx pgx.Tx) error) error { return s.inBoardTx(r.Context(), boardID, fn) },
			announce: func(tx pgx.Tx) error {
				return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID})
			},
		})
	}
}

func (s *Server) reactToChatMessage(adding bool) handler {
	return func(w http.ResponseWriter, r *http.Request, me *user) error {
		messageID, err := pathID(r, "id")
		if err != nil {
			return err
		}
		row, err := s.loadChatMessageRow(r.Context(), messageID)
		if err != nil {
			return err
		}
		// Reacting needs the right to write in the channel, like a message does.
		if err := s.requireChannel(r.Context(), me, row.channelID, true); err != nil {
			return err
		}
		return s.changeReaction(w, r, me, reactionChange{
			column: onChatMessage, itemID: messageID, adding: adding,
			lockItem: `SELECT 1 FROM chat_messages WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, lockArgs: []any{messageID},
			run: func(fn func(tx pgx.Tx) error) error {
				return s.inChannelTx(r.Context(), me, row.channelID, true, fn)
			},
			announce: func(tx pgx.Tx) error {
				return notifyChat(r, tx, chatEvent{Type: eventMessageUpdated, ChannelID: row.channelID, MessageID: messageID, ParentID: deref(row.parentID)})
			},
		})
	}
}

// changeReaction adds or removes the reaction named in the path, as one transaction that also
// sends the live update, and answers with the item's reactions as the caller sees them. Adding
// what is already there and removing what is not are no-ops that still succeed, so that a
// retry or a second tab does no harm.
func (s *Server) changeReaction(w http.ResponseWriter, r *http.Request, me *user, change reactionChange) error {
	emojiName, ok := emoji.Canonical(r.PathValue("emoji"))
	if !ok {
		return badRequest("emoji must be one emoji of the list the app offers")
	}
	// The answer is read in the transaction that checked the access, also when nothing changed,
	// so that somebody who was removed meanwhile gets no names after the check.
	var groups []reactionGroup
	err := change.run(func(tx pgx.Tx) error {
		if tag, err := tx.Exec(r.Context(), change.lockItem, change.lockArgs...); err != nil {
			return err
		} else if tag.RowsAffected() == 0 {
			return errNotFound
		}
		var changed bool
		var err error
		if change.adding {
			changed, err = addReaction(r.Context(), tx, change.column, change.itemID, me.ID, emojiName)
		} else {
			changed, err = removeReaction(r.Context(), tx, change.column, change.itemID, me.ID, emojiName)
		}
		if err != nil {
			return err
		}
		if changed {
			if err := change.announce(tx); err != nil {
				return err
			}
		}
		groups, err = reactionsOfOne(r.Context(), tx, change.column, change.itemID, me.ID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, groups)
	return nil
}

// addReaction reports whether it added one: false when the person had reacted already. A new
// emoji on an item that holds maxReactionEmoji different ones is a 400; the item row is locked,
// so the count cannot move meanwhile.
func addReaction(ctx context.Context, tx pgx.Tx, column, itemID, userID, emojiName string) (bool, error) {
	var distinct int
	var isKnownEmoji bool
	err := tx.QueryRow(ctx,
		`SELECT count(DISTINCT emoji), COALESCE(bool_or(emoji = $2), false) FROM reactions WHERE `+column+` = $1`,
		itemID, emojiName).Scan(&distinct, &isKnownEmoji)
	if err != nil {
		return false, err
	}
	if !isKnownEmoji && distinct >= maxReactionEmoji {
		return false, badRequest("an item holds at most 20 different reactions")
	}
	tag, err := tx.Exec(ctx,
		`INSERT INTO reactions (`+column+`, user_id, emoji) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, itemID, userID, emojiName)
	return tag.RowsAffected() > 0, err
}

func removeReaction(ctx context.Context, tx pgx.Tx, column, itemID, userID, emojiName string) (bool, error) {
	tag, err := tx.Exec(ctx, `DELETE FROM reactions WHERE `+column+` = $1 AND user_id = $2 AND emoji = $3`, itemID, userID, emojiName)
	return tag.RowsAffected() > 0, err
}
