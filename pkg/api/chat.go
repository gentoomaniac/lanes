package api

import (
	"cmp"
	"context"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	maxChatBodyRunes = 4000
	defaultChatPage  = 50
	maxChatPage      = 50
	uuidPattern      = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
)

// Message bodies hold references as #card:<id> and @user:<id>, with lower-case ids like the ones
// the database returns; the web app reads the same grammar (web/src/chat/refs.ts), so an
// upper-case token is plain text on both sides.
var (
	cardRefPattern = regexp.MustCompile(`#card:(` + uuidPattern + `)`)
	userRefPattern = regexp.MustCompile(`@user:(` + uuidPattern + `)`)
	anyRefPattern  = regexp.MustCompile(cardRefPattern.String() + `|` + userRefPattern.String())
)

// chatChannel is a channel the user can read. Name is the team's name or the board's title;
// TeamName is the team of a board channel.
type chatChannel struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	TeamID   *string `json:"team_id"`
	BoardID  *string `json:"board_id"`
	Name     string  `json:"name"`
	TeamName *string `json:"team_name"`
	CanWrite bool    `json:"can_write"`
}

// chatChannelListing is a channel in the user's channel list. Unread counts messages and
// replies of others since the user last marked the channel as read; UnreadMentions is the part
// of them that mentions the user.
type chatChannelListing struct {
	chatChannel
	Unread         int `json:"unread"`
	UnreadMentions int `json:"unread_mentions"`
}

// chatMessage is a message or a reply. The body of a deleted message is empty.
type chatMessage struct {
	ID          string     `json:"id"`
	ChannelID   string     `json:"channel_id"`
	ParentID    *string    `json:"parent_id"`
	UserID      string     `json:"user_id"`
	UserName    string     `json:"user_name"`
	AvatarColor string     `json:"avatar_color"`
	AvatarURL   *string    `json:"avatar_url"`
	Bot         *botBadge  `json:"bot" db:"-"`
	Body        string     `json:"body" doc:"Markdown with #card:<id> and @user:<id> references; empty when deleted."`
	CreatedAt   time.Time  `json:"created_at"`
	EditedAt    *time.Time `json:"edited_at"`
	Deleted     bool       `json:"deleted"`
	ReplyCount  int        `json:"reply_count"`
	LastReplyAt *time.Time `json:"last_reply_at"`
	// Refs resolves the ids in Body for the reader who asked.
	Refs      chatRefs        `json:"refs" db:"-"`
	Reactions []reactionGroup `json:"reactions" db:"-"`
	// Files are the images and files of the message, downloaded from /api/chat/files/<id>.
	Files []chatFile `json:"files" db:"-"`
}

// chatRefs holds what the reader may know about the cards and users a message mentions.
// A card the reader cannot read is present with a null value, so that its title never leaves
// the server; users that do not exist are left out.
type chatRefs struct {
	Cards map[string]*cardTokenRef `json:"cards"`
	Users map[string]chatUserRef   `json:"users"`
}

type chatUserRef struct {
	Name        string    `json:"name"`
	AvatarColor string    `json:"avatar_color"`
	AvatarURL   *string   `json:"avatar_url"`
	Bot         *botBadge `json:"bot"`
}

type chatMember struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	AvatarColor string    `json:"avatar_color"`
	AvatarURL   *string   `json:"avatar_url"`
	Bot         *botBadge `json:"bot" db:"-"`
}

type channelAccess struct{ read, write bool }

func (s *Server) registerChatRoutes() {
	s.routeAuthed("GET /api/chat/channels", s.listChatChannels)
	s.routeAuthed("GET /api/chat/channels/{id}/messages", s.listChatMessages)
	s.routeAuthed("GET /api/chat/channels/{id}/members", s.listChatMembers)
	s.routeAuthed("POST /api/chat/channels/{id}/messages", s.createChatMessage)
	s.routeAuthed("PUT /api/chat/channels/{id}/read", s.markChatRead)
	s.routeAuthed("GET /api/chat/messages/{id}", s.getChatMessage)
	s.routeAuthed("GET /api/chat/messages/{id}/replies", s.listChatReplies)
	s.routeAuthed("PATCH /api/chat/messages/{id}", s.patchChatMessage)
	s.routeAuthed("DELETE /api/chat/messages/{id}", s.deleteChatMessage)
	s.routeAuthed("POST /api/chat/channels/{id}/typing", s.announceTyping)
	s.registerChatFileRoutes()
}

// channelAccessOf says whether the user may read and write the channel. It asks the same
// query as the channel list, so that list, REST and event stream cannot disagree.
func (s *Server) channelAccessOf(ctx context.Context, userID, channelID string) (channelAccess, error) {
	return channelAccessIn(ctx, s.db, userID, channelID)
}

// channelAccessIn is channelAccessOf on the pool or inside a transaction.
func channelAccessIn(ctx context.Context, q querier, userID, channelID string) (channelAccess, error) {
	channels, err := channelsIn(ctx, q, userID, channelID)
	if err != nil || len(channels) == 0 {
		return channelAccess{}, err
	}
	return channelAccess{read: true, write: channels[0].CanWrite}, nil
}

// inChannelTx runs fn in a transaction in which the user was found to still have the access to
// the channel that the request was authorized for. It plans the lock of what changes that access
// (the team, or the board of a board channel), so a member who was removed meanwhile cannot
// post. The team or board of a channel never changes, so it is read before the locks.
func (s *Server) inChannelTx(ctx context.Context, me *user, channelID string, needWrite bool, fn func(tx pgx.Tx) error) error {
	return s.inChannelTxMentioning(ctx, me, channelID, needWrite, nil, fn)
}

// inChannelTxMentioning is inChannelTx for a message that mentions people: they are locked
// with the author first, see keyShared.
func (s *Server) inChannelTxMentioning(ctx context.Context, me *user, channelID string, needWrite bool, mentioned []string, fn func(tx pgx.Tx) error) error {
	users := rowLocks{}
	for _, id := range append([]string{me.ID}, mentioned...) {
		users.raise(id, lockKeyShare)
	}
	return s.inChannelTxLocking(ctx, me, channelID, needWrite, users, fn)
}

// inChannelTxLocking is inChannelTx with the user locks given, for a request that locks the
// author harder than the others do (an upload, see requireStorageFor).
func (s *Server) inChannelTxLocking(ctx context.Context, me *user, channelID string, needWrite bool, users rowLocks, fn func(tx pgx.Tx) error) error {
	plan, err := s.channelLockPlan(ctx, channelID, users)
	if err != nil {
		return err
	}
	return s.inTxPlanned(ctx, plan, func(tx pgx.Tx) error {
		access, err := channelAccessIn(ctx, tx, me.ID, channelID)
		switch {
		case err != nil:
			return err
		case !access.read:
			return errNotFound
		case needWrite && !access.write:
			return errForbidden
		}
		return fn(tx)
	})
}

// channelLockPlan is the locks of what decides the access to the channel: its team, or the board
// of a board channel, besides the users given.
func (s *Server) channelLockPlan(ctx context.Context, channelID string, users rowLocks) (txPlan, error) {
	var teamID, boardID *string
	err := s.db.QueryRow(ctx, `SELECT team_id, board_id FROM chat_channels WHERE id = $1`, channelID).Scan(&teamID, &boardID)
	if err != nil {
		return txPlan{}, err
	}
	plan := txPlan{Users: users, Teams: rowLocks{}}
	if teamID != nil {
		plan.Teams.raise(*teamID, lockShare)
	} else {
		plan.Boards = []string{*boardID}
	}
	return plan, nil
}

// requireChannel fails with 404 unless the user can read the channel, and with 403 if write
// is needed and they cannot.
func (s *Server) requireChannel(ctx context.Context, me *user, channelID string, needWrite bool) error {
	access, err := s.channelAccessOf(ctx, me.ID, channelID)
	switch {
	case err != nil:
		return err
	case !access.read:
		return errNotFound
	case needWrite && !access.write:
		return errForbidden
	}
	return nil
}

// channelsOf lists the channels of the teams the user is in and of the boards they are a
// member of (see isMemberOfBoard). Reading an instance or world board does not give access to
// its channel. Editors write, viewers read. This is the one place that
// decides who may read or write a channel. The list leaves out archived boards; with onlyID
// the result is that channel alone, archived or not: members keep reading the history of an
// archived board but cannot write there. It does not count unread messages, which only the
// channel list needs (see unreadCounts), so that authorization stays cheap.
func (s *Server) channelsOf(ctx context.Context, userID, onlyID string) ([]chatChannel, error) {
	return channelsIn(ctx, s.db, userID, onlyID)
}

// allChannels is the `only` of channelsSQL for the list of every channel of the user.
const allChannels = "NULL::uuid"

// channelsSQL selects the channels that the user may read, with their name and whether the user
// writes in them: the one rule that channelsIn, and the reactions of messages, go by. user and
// only are SQL expressions (a user id; a channel id, or allChannels); see channelsOf for what it
// returns. For allChannels the boards come from accessible_boards, so that the cost follows the
// boards of the user and not all boards; for one channel the access function is asked of its
// board alone.
func channelsSQL(user, only string) string {
	boardAccess := boardRoleAtLeastSQL("b.id", user, roleViewer)
	if only == allChannels {
		boardAccess = "b.id IN (SELECT board_id FROM accessible_boards(" + user + ", " + strconv.Itoa(int(roleViewer)) + "))"
	}
	only = "(" + only + ")"
	return `SELECT ch.id, ch.kind, ch.team_id, ch.board_id, t.name AS name, NULL::text AS team_name, true AS can_write
		   FROM chat_channels ch
		   JOIN teams t ON t.id = ch.team_id
		   JOIN team_members tm ON tm.team_id = t.id AND tm.user_id = ` + user + `
		   WHERE (` + only + ` IS NULL OR ch.id = ` + only + `)
		   UNION ALL
		   SELECT ch.id, ch.kind, ch.team_id, ch.board_id, b.title, t.name,
		          (NOT b.archived AND ` + boardRoleAtLeastSQL("b.id", user, roleEditor) + `)
		   FROM chat_channels ch
		   JOIN boards b ON b.id = ch.board_id
		   LEFT JOIN teams t ON t.id = b.owner_team_id
		   WHERE (` + only + ` IS NULL OR ch.id = ` + only + `) AND (NOT b.archived OR ` + only + ` IS NOT NULL) AND ` +
		boardAccess
}

func channelsIn(ctx context.Context, db querier, userID, onlyID string) ([]chatChannel, error) {
	var rows pgx.Rows
	var err error
	if onlyID == "" {
		rows, err = db.Query(ctx,
			`SELECT c.* FROM (`+channelsSQL("$1::uuid", allChannels)+`) c
			 ORDER BY c.kind DESC, lower(c.name), c.id`, userID)
	} else {
		rows, err = db.Query(ctx,
			`SELECT c.* FROM (`+channelsSQL("$1::uuid", "$2::uuid")+`) c
			 ORDER BY c.kind DESC, lower(c.name), c.id`, userID, onlyID)
	}
	if err != nil {
		return nil, err
	}
	channels, err := pgx.CollectRows(rows, pgx.RowToStructByPos[chatChannel])
	if channels == nil {
		channels = []chatChannel{}
	}
	return channels, err
}

// unreadCounts counts, per channel, the messages and replies of others since the user last read
// it, and those that mention the user. Channels without unread messages are not in the result.
func (s *Server) unreadCounts(ctx context.Context, userID string, channelIDs []string) (map[string]chatChannelListing, error) {
	rows, err := s.db.Query(ctx,
		`SELECT cr.channel_id, count(*), count(*) FILTER (WHERE position('@user:' || $1::text IN m.body) > 0)
		 FROM chat_reads cr
		 JOIN chat_messages m ON m.channel_id = cr.channel_id AND m.created_at > cr.last_read_at
		 WHERE cr.user_id = $1::uuid AND cr.channel_id = ANY($2::uuid[]) AND m.user_id <> $1::uuid AND m.deleted_at IS NULL
		 GROUP BY cr.channel_id`, userID, channelIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]chatChannelListing{}
	for rows.Next() {
		var channelID string
		var count chatChannelListing
		if err := rows.Scan(&channelID, &count.Unread, &count.UnreadMentions); err != nil {
			return nil, err
		}
		counts[channelID] = count
	}
	return counts, rows.Err()
}

// listChatChannels also starts the read marker of channels the user has not seen before at
// "now": a new team member is not greeted by the whole history as unread.
func (s *Server) listChatChannels(w http.ResponseWriter, r *http.Request, me *user) error {
	channels, err := s.channelsOf(r.Context(), me.ID, "")
	if err != nil {
		return err
	}
	ids := make([]string, len(channels))
	for i, c := range channels {
		ids[i] = c.ID
	}
	// Counted before the markers below are started, so that a new channel has nothing unread.
	counts, err := s.unreadCounts(r.Context(), me.ID, ids)
	if err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(),
			`INSERT INTO chat_reads (channel_id, user_id, last_read_at)
			 SELECT unnest($2::uuid[]), $1, now() ON CONFLICT DO NOTHING`, me.ID, ids)
		return err
	})
	if err != nil {
		return err
	}
	listing := make([]chatChannelListing, len(channels))
	for i, c := range channels {
		listing[i] = chatChannelListing{chatChannel: c, Unread: counts[c.ID].Unread, UnreadMentions: counts[c.ID].UnreadMentions}
	}
	writeJSON(w, http.StatusOK, listing)
	return nil
}

var chatMessageQuery = `SELECT m.id, m.channel_id, m.parent_id, m.user_id, u.name, u.avatar_color, ` + avatarURLColumn("u.") + `,
	       CASE WHEN m.deleted_at IS NULL THEN m.body ELSE '' END, m.created_at, m.edited_at,
	       m.deleted_at IS NOT NULL,
	       (SELECT count(*) FROM chat_messages r WHERE r.parent_id = m.id AND r.deleted_at IS NULL),
	       (SELECT max(r.created_at) FROM chat_messages r WHERE r.parent_id = m.id AND r.deleted_at IS NULL)
	FROM chat_messages m JOIN users u ON u.id = m.user_id `

// queryChatMessages runs a chatMessageQuery with the given WHERE/ORDER clause and resolves the
// references in the bodies for the reader.
func (s *Server) queryChatMessages(ctx context.Context, db querier, readerID, clauses string, args ...any) ([]chatMessage, error) {
	rows, err := db.Query(ctx, chatMessageQuery+clauses, args...)
	if err != nil {
		return nil, err
	}
	messages, err := pgx.CollectRows(rows, pgx.RowToStructByPos[chatMessage])
	if err != nil {
		return nil, err
	}
	err = attachBotBadges(ctx, db, &readerID, messages, func(m *chatMessage) (string, **botBadge) {
		return m.UserID, &m.Bot
	})
	if err != nil {
		return nil, err
	}
	if err := s.resolveChatRefs(ctx, db, readerID, messages); err != nil {
		return nil, err
	}
	if err := fillChatFiles(ctx, db, messages); err != nil {
		return nil, err
	}
	err = fillReactions(ctx, db, onChatMessage, readerID, messages,
		func(m *chatMessage) string { return m.ID }, func(m *chatMessage, groups []reactionGroup) { m.Reactions = groups })
	return messages, err
}

// resolveChatRefs fills Refs of each message with what the reader may know about the ids in
// its body.
func (s *Server) resolveChatRefs(ctx context.Context, db querier, readerID string, messages []chatMessage) error {
	var cardIDs, userIDs []string
	for _, m := range messages {
		cardIDs = append(cardIDs, refIDs(cardRefPattern, m.Body)...)
		userIDs = append(userIDs, refIDs(userRefPattern, m.Body)...)
	}
	knownUsers := map[string]chatUserRef{}
	visibleCards, err := readableCardRefs(ctx, db, &readerID, cardIDs)
	if err != nil {
		return err
	}
	if len(userIDs) > 0 {
		rows, err := db.Query(ctx, `SELECT id, name, avatar_color, `+avatarURLColumn("")+` FROM users WHERE id = ANY($1::uuid[])`, userIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var ref chatUserRef
			if err := rows.Scan(&id, &ref.Name, &ref.AvatarColor, &ref.AvatarURL); err != nil {
				return err
			}
			knownUsers[id] = ref
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	mentioned := make([]string, 0, len(knownUsers))
	for id := range knownUsers {
		mentioned = append(mentioned, id)
	}
	badges, err := botBadgesOf(ctx, db, &readerID, mentioned)
	if err != nil {
		return err
	}
	for id, badge := range badges {
		ref := knownUsers[id]
		ref.Bot = badge
		knownUsers[id] = ref
	}
	for i := range messages {
		refs := chatRefs{Cards: map[string]*cardTokenRef{}, Users: map[string]chatUserRef{}}
		for _, id := range refIDs(cardRefPattern, messages[i].Body) {
			if card, ok := visibleCards[id]; ok {
				refs.Cards[id] = &card
			} else {
				refs.Cards[id] = nil
			}
		}
		for _, id := range refIDs(userRefPattern, messages[i].Body) {
			if user, ok := knownUsers[id]; ok {
				refs.Users[id] = user
			}
		}
		messages[i].Refs = refs
	}
	return nil
}

func refIDs(pattern *regexp.Regexp, body string) []string {
	var ids []string
	// The reference grammar only matches lower-case canonical ids, so a match is already in the
	// database's spelling.
	for _, match := range pattern.FindAllStringSubmatch(body, -1) {
		ids = append(ids, match[1])
	}
	return ids
}

// messagePage is a page of messages in reading order (oldest first). HasMore tells whether
// there are older ones to load.
type messagePage struct {
	Messages []chatMessage `json:"messages"`
	HasMore  bool          `json:"has_more"`
}

// listChatMessages returns the newest top-level messages, or the ones before the message with
// id `before`.
func (s *Server) listChatMessages(w http.ResponseWriter, r *http.Request, me *user) error {
	channelID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.requireChannel(r.Context(), me, channelID, false); err != nil {
		return err
	}
	limit, before, err := pageParams(r, defaultChatPage, maxChatPage)
	if err != nil {
		return err
	}
	messages, err := s.queryChatMessages(r.Context(), s.db, me.ID,
		`WHERE m.channel_id = $1 AND m.parent_id IS NULL
		   AND ($2::uuid IS NULL OR (m.created_at, m.id) < (SELECT b.created_at, b.id FROM chat_messages b
		                                         WHERE b.id = $2 AND b.channel_id = $1 AND b.parent_id IS NULL))
		 ORDER BY m.created_at DESC, m.id DESC LIMIT $3`, channelID, before, limit+1)
	if err != nil {
		return err
	}
	messages, hasMore := trimPage(messages, limit)
	page := messagePage{HasMore: hasMore}
	slices.Reverse(messages)
	page.Messages = messages
	writeJSON(w, http.StatusOK, page)
	return nil
}

// listChatMembers returns the people who can be mentioned in the channel.
func (s *Server) listChatMembers(w http.ResponseWriter, r *http.Request, me *user) error {
	channelID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.requireChannel(r.Context(), me, channelID, false); err != nil {
		return err
	}
	var teamID, boardID *string
	err = s.db.QueryRow(r.Context(), `SELECT team_id, board_id FROM chat_channels WHERE id = $1`, channelID).Scan(&teamID, &boardID)
	if err != nil {
		return err
	}
	members := []chatMember{}
	if boardID != nil {
		boardMembers, err := boardMembers(r.Context(), s.db, *boardID, nil)
		if err != nil {
			return err
		}
		for _, m := range boardMembers {
			members = append(members, chatMember{ID: m.UserID, Name: m.Name, AvatarColor: m.AvatarColor, AvatarURL: m.AvatarURL, Bot: m.Bot})
		}
	} else {
		rows, err := s.db.Query(r.Context(),
			`SELECT u.id, u.name, u.avatar_color, `+avatarURLColumn("u.")+` FROM team_members tm JOIN users u ON u.id = tm.user_id
			 WHERE tm.team_id = $1 ORDER BY lower(u.name), u.id`, *teamID)
		if err != nil {
			return err
		}
		if members, err = pgx.CollectRows(rows, pgx.RowToStructByPos[chatMember]); err != nil {
			return err
		}
		err = attachBotBadges(r.Context(), s.db, viewerOf(r.Context()), members, func(m *chatMember) (string, **botBadge) {
			return m.ID, &m.Bot
		})
		if err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, members)
	return nil
}

type chatMessageRequest struct {
	Body     string  `json:"body"`
	ParentID *string `json:"parent_id"`
	// FileIDs are drafts the author uploaded to this channel; they become files of the message.
	FileIDs []string `json:"file_ids"`
}

// readChatBody decodes the request and checks the body; the body is stored as sent (Markdown
// with #card:<id> and @user:<id>), only surrounding whitespace is trimmed. A message may have no
// text when it has files; whether it does is for the handler to check.
func readChatBody(r *http.Request) (chatMessageRequest, error) {
	var req chatMessageRequest
	if err := readJSON(r, &req); err != nil {
		return req, err
	}
	req.Body = strings.TrimSpace(req.Body)
	if req.Body == "" && len(req.FileIDs) == 0 {
		return req, badRequest("body or file_ids is required")
	}
	if len(req.FileIDs) > maxChatFilesPerMessage {
		return req, badRequest("a message has at most " + strconv.Itoa(maxChatFilesPerMessage) + " files")
	}
	if utf8.RuneCountInString(req.Body) > maxChatBodyRunes {
		return req, badRequest("body is longer than " + strconv.Itoa(maxChatBodyRunes) + " characters")
	}
	return req, nil
}

func (s *Server) createChatMessage(w http.ResponseWriter, r *http.Request, me *user) error {
	channelID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.requireChannel(r.Context(), me, channelID, true); err != nil {
		return err
	}
	req, err := readChatBody(r)
	if err != nil {
		return err
	}
	if req.ParentID != nil {
		// Replies are one level deep: the parent must be a top-level message of this channel.
		parent, err := parseID(*req.ParentID)
		if err != nil {
			return badRequest("parent_id must be a message id")
		}
		req.ParentID = &parent
		var parentOK bool
		err = s.db.QueryRow(r.Context(),
			`SELECT EXISTS (SELECT 1 FROM chat_messages WHERE id = $1 AND channel_id = $2 AND parent_id IS NULL)`,
			*req.ParentID, channelID).Scan(&parentOK)
		if err != nil {
			return err
		}
		if !parentOK {
			return badRequest("parent_id is not a message of this channel")
		}
	}
	parentID := ""
	if req.ParentID != nil {
		parentID = *req.ParentID
	}
	var messageID string
	var saved chatMessage
	err = s.inChannelTxMentioning(r.Context(), me, channelID, true, mentionedUserIDs(req.Body), func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(),
			`INSERT INTO chat_messages (channel_id, parent_id, user_id, body) VALUES ($1, $2, $3, $4) RETURNING id`,
			channelID, req.ParentID, me.ID, req.Body).Scan(&messageID)
		if err != nil {
			return err
		}
		if err := claimChatFiles(r.Context(), tx, messageID, channelID, me.ID, req.FileIDs); err != nil {
			return err
		}
		var boardID, teamID *string
		err = tx.QueryRow(r.Context(), `SELECT board_id, team_id FROM chat_channels WHERE id = $1`, channelID).
			Scan(&boardID, &teamID)
		if err != nil {
			return err
		}
		excerpt, err := chatExcerpt(r.Context(), tx, req.Body)
		if err != nil {
			return err
		}
		excerpt = cmp.Or(excerpt, "(file)")
		data := map[string]any{"channel_id": channelID, "excerpt": excerpt}
		mentioned := mentionedUserIDs(req.Body)
		if len(mentioned) > 0 {
			err = recordActivity(r.Context(), tx, activityEntry{
				BoardID: boardID, TeamID: teamID, ChatMessageID: &messageID, ActorID: me.ID, Kind: activityChatMentioned,
				Data: data, Direct: mentioned,
			})
			if err != nil {
				return err
			}
		}
		// Whoever was mentioned has the mention already; the others get the message if they asked
		// for all of them. Without anyone who did, there is nothing to record.
		var anyoneAsked bool
		err = tx.QueryRow(r.Context(),
			`SELECT EXISTS (SELECT 1 FROM users WHERE browser_chat_messages AND id <> $1)`, me.ID).Scan(&anyoneAsked)
		if err != nil {
			return err
		}
		if anyoneAsked {
			err = recordActivity(r.Context(), tx, activityEntry{
				BoardID: boardID, TeamID: teamID, ChatMessageID: &messageID, ActorID: me.ID, Kind: activityChatMessage,
				Data: data, AllChatReaders: true, ExceptUsers: mentioned,
			})
			if err != nil {
				return err
			}
		}
		if err := notifyChat(r, tx, chatEvent{Type: eventMessageCreated, ChannelID: channelID, MessageID: messageID, ParentID: parentID}); err != nil {
			return err
		}
		saved, err = s.loadChatMessage(r.Context(), tx, me.ID, messageID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

// chatExcerptRunes is how much of a message a notification keeps.
const chatExcerptRunes = 140

// chatExcerpt is the start of a message for a notification: @user:<id> becomes the user's name
// and the rest stays as written, Markdown included. A card reference becomes "a card" and not
// its title, because the title belongs to whoever can read the card, and the excerpt is stored
// once for every recipient.
func chatExcerpt(ctx context.Context, tx pgx.Tx, body string) (string, error) {
	names := map[string]string{}
	if ids := refIDs(userRefPattern, body); len(ids) > 0 {
		rows, err := tx.Query(ctx, `SELECT id, name FROM users WHERE id = ANY($1::uuid[])`, ids)
		if err != nil {
			return "", err
		}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				return "", err
			}
			names[id] = name
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
	}
	// One pass over the body: a replaced name that looks like a reference is not read as one.
	text := anyRefPattern.ReplaceAllStringFunc(body, func(ref string) string {
		if id, isUser := strings.CutPrefix(ref, "@user:"); isUser {
			return "@" + cmp.Or(names[id], "unknown user")
		}
		return "a card"
	})
	if runes := []rune(text); len(runes) > chatExcerptRunes {
		text = string(runes[:chatExcerptRunes]) + "…"
	}
	return text, nil
}

// loadChatMessage reads one message with its reactions as the reader sees them. A mutation
// calls it in its transaction, which checked that the reader may still write in the channel, so
// that nothing is read after the access was lost.
func (s *Server) loadChatMessage(ctx context.Context, db querier, readerID, messageID string) (chatMessage, error) {
	messages, err := s.queryChatMessages(ctx, db, readerID, `WHERE m.id = $1`, messageID)
	if err != nil {
		return chatMessage{}, err
	}
	if len(messages) == 0 {
		return chatMessage{}, errNotFound
	}
	return messages[0], nil
}

// markChatRead marks everything in the channel as read, and the user's notifications about its messages.
func (s *Server) markChatRead(w http.ResponseWriter, r *http.Request, me *user) error {
	channelID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.requireChannel(r.Context(), me, channelID, false); err != nil {
		return err
	}
	err = s.inChannelTx(r.Context(), me, channelID, false, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(),
			`INSERT INTO chat_reads (channel_id, user_id, last_read_at) VALUES ($1, $2, now())
			 ON CONFLICT (channel_id, user_id) DO UPDATE SET last_read_at = excluded.last_read_at`, channelID, me.ID)
		if err != nil {
			return err
		}
		// What the channel's messages put in the notification list is read with the channel.
		_, err = tx.Exec(r.Context(),
			`UPDATE notifications n SET read_at = now()
			 FROM activity a JOIN chat_messages m ON m.id = a.chat_message_id
			 WHERE a.id = n.activity_id AND m.channel_id = $1 AND n.user_id = $2 AND n.read_at IS NULL`, channelID, me.ID)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// chatMessageRow is what the message handlers need to decide whether a request is allowed.
type chatMessageRow struct {
	channelID string
	parentID  *string
	authorID  string
	deleted   bool
}

func (s *Server) loadChatMessageRow(ctx context.Context, messageID string) (chatMessageRow, error) {
	var row chatMessageRow
	err := s.db.QueryRow(ctx, `SELECT channel_id, parent_id, user_id, deleted_at IS NOT NULL FROM chat_messages WHERE id = $1`,
		messageID).Scan(&row.channelID, &row.parentID, &row.authorID, &row.deleted)
	return row, err
}

func (s *Server) getChatMessage(w http.ResponseWriter, r *http.Request, me *user) error {
	messageID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	row, err := s.loadChatMessageRow(r.Context(), messageID)
	if err != nil {
		return err
	}
	if err := s.requireChannel(r.Context(), me, row.channelID, false); err != nil {
		return err
	}
	message, err := s.loadChatMessage(r.Context(), s.db, me.ID, messageID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, message)
	return nil
}

// listChatReplies returns the newest replies of a message, or the ones before the reply with id
// `before`, like listChatMessages.
func (s *Server) listChatReplies(w http.ResponseWriter, r *http.Request, me *user) error {
	messageID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	row, err := s.loadChatMessageRow(r.Context(), messageID)
	if err != nil {
		return err
	}
	if err := s.requireChannel(r.Context(), me, row.channelID, false); err != nil {
		return err
	}
	limit, before, err := pageParams(r, defaultChatPage, maxChatPage)
	if err != nil {
		return err
	}
	replies, err := s.queryChatMessages(r.Context(), s.db, me.ID,
		`WHERE m.parent_id = $1
		   AND ($2::uuid IS NULL OR (m.created_at, m.id) < (SELECT b.created_at, b.id FROM chat_messages b
		                                         WHERE b.id = $2 AND b.parent_id = $1))
		 ORDER BY m.created_at DESC, m.id DESC LIMIT $3`, messageID, before, limit+1)
	if err != nil {
		return err
	}
	replies, hasMore := trimPage(replies, limit)
	page := messagePage{HasMore: hasMore}
	slices.Reverse(replies)
	page.Messages = replies
	writeJSON(w, http.StatusOK, page)
	return nil
}

// requireOwnChatMessage allows only the author, and only while they can still write in the
// channel. A deleted message is gone for everybody.
func (s *Server) requireOwnChatMessage(r *http.Request, me *user, messageID string) (chatMessageRow, error) {
	row, err := s.loadChatMessageRow(r.Context(), messageID)
	if err != nil {
		return row, err
	}
	if err := s.requireChannel(r.Context(), me, row.channelID, true); err != nil {
		return row, err
	}
	if row.authorID != me.ID {
		return row, newError(http.StatusForbidden, "only the author can change a message")
	}
	if row.deleted {
		return row, errNotFound
	}
	return row, nil
}

func (s *Server) patchChatMessage(w http.ResponseWriter, r *http.Request, me *user) error {
	messageID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	row, err := s.requireOwnChatMessage(r, me, messageID)
	if err != nil {
		return err
	}
	req, err := readChatBody(r)
	if err != nil {
		return err
	}
	var saved chatMessage
	err = s.inChannelTx(r.Context(), me, row.channelID, true, func(tx pgx.Tx) error {
		// Deleted meanwhile (another tab): nothing may be added to it.
		edited, err := tx.Exec(r.Context(), `UPDATE chat_messages SET body = $2, edited_at = now() WHERE id = $1 AND deleted_at IS NULL`, messageID, req.Body)
		if err != nil {
			return err
		}
		if edited.RowsAffected() == 0 {
			return errNotFound
		}
		if err := claimChatFiles(r.Context(), tx, messageID, row.channelID, me.ID, req.FileIDs); err != nil {
			return err
		}
		var hasFiles bool
		err = tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM chat_files WHERE message_id = $1)`, messageID).Scan(&hasFiles)
		if err != nil {
			return err
		}
		if req.Body == "" && !hasFiles {
			return badRequest("body is required")
		}
		if err := notifyChat(r, tx, chatEvent{Type: eventMessageUpdated, ChannelID: row.channelID, MessageID: messageID, ParentID: deref(row.parentID)}); err != nil {
			return err
		}
		saved, err = s.loadChatMessage(r.Context(), tx, me.ID, messageID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// deleteChatMessage keeps the row, so that the thread of a deleted message stays readable,
// but drops the body and the files.
func (s *Server) deleteChatMessage(w http.ResponseWriter, r *http.Request, me *user) error {
	messageID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	row, err := s.requireOwnChatMessage(r, me, messageID)
	if err != nil {
		return err
	}
	var keys []string
	err = s.inChannelTx(r.Context(), me, row.channelID, true, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE chat_messages SET body = '', deleted_at = now() WHERE id = $1`, messageID)
		if err != nil {
			return err
		}
		// The row stays, so its files go by hand; the stored ones after the commit.
		if keys, err = deleteChatFileRows(r.Context(), tx, `message_id = $1`, messageID); err != nil {
			return err
		}
		// The row stays for the thread, so the cascade does not clear its reactions.
		_, err = tx.Exec(r.Context(), `DELETE FROM reactions WHERE chat_message_id = $1`, messageID)
		if err != nil {
			return err
		}
		return notifyChat(r, tx, chatEvent{Type: eventMessageDeleted, ChannelID: row.channelID, MessageID: messageID, ParentID: deref(row.parentID)})
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
