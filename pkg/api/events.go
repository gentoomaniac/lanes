package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	notifyChannel     = "board_events"
	chatNotifyChannel = "chat_events"
	// userNotifyChannel carries userEvents: a user whose sessions were ended must lose their
	// open streams too, on every server process.
	userNotifyChannel = "user_events"
	clientIDHeader    = "X-Client-Id"

	// subscriberBuffer is how many events a stream may lag behind before it is dropped; the
	// browser then reconnects and refetches the board.
	subscriberBuffer = 32

	pingInterval = 25 * time.Second
	// frameWriteTimeout ends a stream whose reader stopped reading, so that its handler does
	// not block forever (it also runs the session check and notices revocation).
	frameWriteTimeout = 10 * time.Second

	// Caps on open streams, so that nobody can tie up the server with them. A browser tab
	// holds one stream. Over the cap per user a new stream gets 429, over the cap of the
	// process 503.
	maxStreamsPerUser = 20
	maxStreams        = 5000

	minListenBackoff = time.Second
	maxListenBackoff = 30 * time.Second
)

// event tells the viewers of a board that something changed. It carries ids only: clients
// refetch what they show. It is the payload of pg_notify, which is limited to 8000 bytes.
type event struct {
	BoardID string    `json:"board_id"`
	Type    eventType `json:"type"`
	CardID  string    `json:"card_id,omitempty"`
	ListID  string    `json:"list_id,omitempty"`
	// ClientID is the X-Client-Id of the request that caused the change, so that this tab can
	// ignore its own events.
	ClientID string `json:"client_id,omitempty"`
}

// emitBoardEvent sends the event to every server process (including this one) through Postgres.
// It runs in the transaction of the change, so that Postgres delivers it exactly when the change
// commits: a rolled-back change never notifies and a committed one always does. Workers without
// a request use it too, with an empty clientID. Nothing else may call pg_notify on the pool
// (TestPgNotifyOnlyInTheEmittersAndInTransactions).
func emitBoardEvent(ctx context.Context, tx pgx.Tx, clientID string, e event) error {
	e.ClientID = clientID
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `SELECT pg_notify($1, $2)`, notifyChannel, string(payload))
	return err
}

// notify is emitBoardEvent for a request: the event carries the tab id of the request.
func notify(r *http.Request, tx pgx.Tx, e event) error {
	return emitBoardEvent(r.Context(), tx, clientID(r), e)
}

// clientID is the tab id the frontend sends so that it can skip its own events. Longer values
// are dropped: they are not ours, and they could push the payload over the NOTIFY size limit.
func clientID(r *http.Request) string {
	id := r.Header.Get(clientIDHeader)
	if len(id) > 64 {
		return ""
	}
	return id
}

// notifyTeamBoards sends an event of the given type for every board of the team.
func notifyTeamBoards(r *http.Request, tx pgx.Tx, teamID string, typ eventType) error {
	_, err := tx.Exec(r.Context(),
		`SELECT pg_notify($2, json_build_object('board_id', b.id, 'type', $3::text, 'client_id', $4::text)::text)
		 FROM boards b WHERE `+boardsOfTeamSQL,
		teamID, notifyChannel, string(typ), clientID(r))
	return err
}
