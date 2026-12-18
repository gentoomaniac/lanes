package api

// eventType is the type of a live event: what the clients of the event stream switch on
// (web/src/board/liveUpdates.ts, web/src/chat), so the strings never change. The types are
// grouped by the payload that carries them.
type eventType string

// The types of event, the payload of a board's viewers.
const (
	eventAccessRevoked   eventType = "access.revoked"   // only to the subscriber who lost access
	eventOverviewChanged eventType = "overview.changed" // a hint for the overview streams of some users, see emitOverviewHints
	eventOverviewVisited eventType = "overview.visited" // like overview.changed, and the recent boards changed
	eventTeamChanged     eventType = "team.changed"     // to one user: a team they are in, or were in, changed
	eventBoardUpdated    eventType = "board.updated"
	eventBoardDeleted    eventType = "board.deleted"
	eventMembersChanged  eventType = "members.changed"
	eventListCreated     eventType = "list.created"
	eventListUpdated     eventType = "list.updated"
	eventListMoved       eventType = "list.moved"
	eventListDeleted     eventType = "list.deleted"
	eventCardCreated     eventType = "card.created"
	eventCardUpdated     eventType = "card.updated"
	eventCardMoved       eventType = "card.moved"
	eventCardDeleted     eventType = "card.deleted"
	eventCardLinks       eventType = "card.links"  // a link of the card was added or removed
	eventCardDetail      eventType = "card.detail" // labels, members, checklists, comments
)

// The types of chatEvent.
const (
	eventMessageCreated  eventType = "message.created"
	eventMessageUpdated  eventType = "message.updated"
	eventMessageDeleted  eventType = "message.deleted"
	eventTyping          eventType = "typing" // somebody is typing in a channel or thread
	eventChannelsChanged eventType = "channels.changed"
)

// The types of userEvent.
const (
	eventUserRevoked  eventType = "user.revoked"  // all streams of the user end
	eventTokenRevoked eventType = "token.revoked" // the streams opened with the token end
	// eventSessionEnded ends the streams of one session, eventOtherSessionsEnded those of every
	// session but one. Streams opened with a token are not touched.
	eventSessionEnded       eventType = "session.ended"
	eventOtherSessionsEnded eventType = "sessions.others_ended"
)
