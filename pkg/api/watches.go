package api

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// Watches subscribe a user to what happens on a card, a list or a board (see "Notifications"
// in docs/design.md). Only real members may watch, the rule board chat uses as well.

// watchTargets say how to find the board of each watchable object kind.
var watchTargets = map[string]objectKind{"card": kindCard, "list": kindList}

func (s *Server) registerWatchRoutes() {
	for _, kind := range []string{"cards", "lists", "boards"} {
		object := kind[:len(kind)-1]
		s.routeAuthed("PUT /api/"+kind+"/{id}/watch", s.setWatch(object, true))
		s.routeAuthed("DELETE /api/"+kind+"/{id}/watch", s.setWatch(object, false))
	}
}

// setWatch watches or unwatches the card, list or board of the path. Both need the board
// membership that chat needs, so someone who only views a public board gets 403. The check and
// the change run under the board lock, which dropWatchesWithoutMembership takes as well (see
// there), so a watch cannot be added after the cleanup that follows a removal has run.
func (s *Server) setWatch(object string, watching bool) handler {
	return func(w http.ResponseWriter, r *http.Request, me *user) error {
		objectID, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var boardID string
		if object == "board" {
			boardID = objectID
			_, err = s.requireBoardRole(r.Context(), me, boardID, roleObserver)
		} else {
			boardID, err = s.requireRoleFor(r.Context(), me, watchTargets[object], objectID, roleObserver)
		}
		if err != nil {
			return err
		}
		err = s.inTx(r.Context(), func(tx pgx.Tx) error {
			if err := lockBoard(r.Context(), tx, boardID); err != nil {
				return err
			}
			var isMember bool
			err := tx.QueryRow(r.Context(),
				`SELECT EXISTS (SELECT 1 FROM boards b `+memberOfBoardJoin+` WHERE b.id = $2 AND `+isMemberOfBoard+`)`,
				me.ID, boardID).Scan(&isMember)
			if err != nil {
				return err
			}
			if !isMember {
				return newError(http.StatusForbidden, "only members of the board can watch")
			}
			if !watching {
				_, err = tx.Exec(r.Context(),
					`DELETE FROM watches WHERE user_id = $1 AND object_kind = $2 AND object_id = $3`, me.ID, object, objectID)
				return err
			}
			_, err = tx.Exec(r.Context(),
				`INSERT INTO watches (user_id, object_kind, object_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
				me.ID, object, objectID)
			return err
		})
		if err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// autoWatch makes the user watch an object they just created or were added to, if their
// setting (a boolean column of users) says so and they are a member of the board. The caller
// must hold lockBoard on the board (see dropWatchesWithoutMembership), or the board is new and
// nobody else can reach it yet.
func autoWatch(ctx context.Context, tx pgx.Tx, setting, userID, objectKind, objectID, boardID string) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO watches (user_id, object_kind, object_id)
		 SELECT u.id, $2, $3 FROM users u, boards b `+memberOfBoardJoin+`
		 WHERE u.id = $1::uuid AND b.id = $4 AND u.`+setting+` AND `+isMemberOfBoard+`
		 ON CONFLICT DO NOTHING`,
		userID, objectKind, objectID, boardID)
	return err
}

// dropWatchesWithoutMembership deletes the watches on the boards selected by boardWhere (a
// constant condition on boards b, with its arguments from $1) whose users are not members of
// the board any more. Call it in the transaction that removed the membership, after any team
// lock. It locks those boards (id order) FOR UPDATE first: everything that adds a watch (the
// watch endpoints and autoWatch) holds that lock on its board, so it either commits before this
// delete runs, and the delete sees its watch, or waits and then sees the membership gone.
func dropWatchesWithoutMembership(ctx context.Context, tx pgx.Tx, boardWhere string, args ...any) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM boards b WHERE `+boardWhere+` ORDER BY b.id FOR UPDATE`, args...); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`DELETE FROM watches w USING boards b
		 WHERE (`+boardWhere+`)
		   AND NOT EXISTS (SELECT 1 FROM board_members bm WHERE bm.board_id = b.id AND bm.user_id = w.user_id)
		   AND NOT (b.visibility = 'team' AND EXISTS (SELECT 1 FROM team_members tm
		                                              WHERE tm.team_id = b.team_id AND tm.user_id = w.user_id))
		   AND ((w.object_kind = 'board' AND w.object_id = b.id)
		     OR (w.object_kind = 'list' AND w.object_id IN (SELECT id FROM lists WHERE board_id = b.id))
		     OR (w.object_kind = 'card' AND w.object_id IN (SELECT id FROM cards WHERE board_id = b.id)))`, args...)
	return err
}

// watchedByMe returns the ids of the lists and cards of the board the user watches directly,
// and whether they watch the board.
func (s *Server) watchedByMe(ctx context.Context, userID, boardID string) (watchingBoard bool, lists, cards map[string]bool, err error) {
	lists, cards = map[string]bool{}, map[string]bool{}
	rows, err := s.db.Query(ctx,
		`SELECT object_kind, object_id::text FROM watches
		 WHERE user_id = $1 AND ((object_kind = 'board' AND object_id = $2)
		   OR (object_kind = 'list' AND object_id IN (SELECT id FROM lists WHERE board_id = $2))
		   OR (object_kind = 'card' AND object_id IN (SELECT id FROM cards WHERE board_id = $2)))`, userID, boardID)
	if err != nil {
		return false, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, objectID string
		if err := rows.Scan(&kind, &objectID); err != nil {
			return false, nil, nil, err
		}
		switch kind {
		case "board":
			watchingBoard = true
		case "list":
			lists[objectID] = true
		case "card":
			cards[objectID] = true
		}
	}
	return watchingBoard, lists, cards, rows.Err()
}
