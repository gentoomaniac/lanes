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
	// maxTokenStreamsPerUser is how many of a user's streams may be opened with API tokens
	// (agents, scripts, `lanes mcp`), which are the automatable ones. Tabs open with a session and
	// are not counted, so tokens can never take more than this share of maxStreamsPerUser.
	maxTokenStreamsPerUser = 8

	minListenBackoff = time.Second
	maxListenBackoff = 30 * time.Second
)

// event tells the viewers of a board that something changed. It carries ids only: clients
// refetch what they show. It is the payload of pg_notify, which is limited to 8000 bytes.
type event struct {
	BoardID string    `json:"board_id,omitempty"`
	Type    eventType `json:"type"`
	CardID  string    `json:"card_id,omitempty"`
	ListID  string    `json:"list_id,omitempty"`
	// Audience makes the event a hint for the overview streams of the users it describes
	// (overview.changed and the like), which has no board.
	Audience *overviewAudience `json:"audience,omitempty"`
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

// maxHintUsers is how many explicit users one hint names, which keeps its payload far below the
// limit of a notification.
const maxHintUsers = 100

// overviewAudience says whom an overview hint is for, as a description that each server resolves
// against the users whose overview streams it holds: the users listed, the members of a team and
// the users who visited a board. Any part may be empty. A hint never names the members of a team
// or the visitors of a board one by one: a team of 500 is one notification.
type overviewAudience struct {
	UserIDs        []string `json:"users,omitempty"`
	TeamID         string   `json:"team,omitempty"`
	VisitedBoardID string   `json:"board_visitors,omitempty"`
}

// emitOverviewHints sends a hint of the type for the audience in the transaction of the change,
// like emitBoardEvent: one notification, or one more for each hundred explicit users. A change
// that can give or take boards names exactly the users it concerns, so that the overview streams
// of everybody else never hear of it and do no work for the changes of others.
func emitOverviewHints(ctx context.Context, tx pgx.Tx, typ eventType, who overviewAudience) error {
	users := who.UserIDs
	for isFirst := true; isFirst || len(users) > 0; isFirst = false {
		part := overviewAudience{UserIDs: users[:min(len(users), maxHintUsers)]}
		if isFirst {
			part.TeamID, part.VisitedBoardID = who.TeamID, who.VisitedBoardID
		}
		users = users[len(part.UserIDs):]
		if len(part.UserIDs) == 0 && part.TeamID == "" && part.VisitedBoardID == "" {
			return nil
		}
		if err := emitBoardEvent(ctx, tx, "", event{Type: typ, Audience: &part}); err != nil {
			return err
		}
	}
	return nil
}

// importedBoardAudience is who gets the board of a Trello import: its owner (the importer, or the
// team's members) and the people the import mapped onto it as members.
func importedBoardAudience(importerID string, teamID *string, memberIDs []string) overviewAudience {
	who := overviewAudience{UserIDs: append([]string{importerID}, memberIDs...)}
	if teamID != nil {
		who.TeamID = *teamID
	}
	return who
}

// notifyTeamBoards sends an event of the given type for every board of the team.
func notifyTeamBoards(r *http.Request, tx pgx.Tx, teamID string, typ eventType) error {
	_, err := tx.Exec(r.Context(),
		`SELECT pg_notify($2, json_build_object('board_id', b.id, 'type', $3::text, 'client_id', $4::text)::text)
		 FROM boards b WHERE `+boardsOfTeamSQL,
		teamID, notifyChannel, string(typ), clientID(r))
	return err
}
