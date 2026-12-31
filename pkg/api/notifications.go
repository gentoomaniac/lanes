package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Columns of users that say what a user watches automatically.
const (
	settingWatchCreatedBoards = "watch_created_boards"
	settingWatchCreatedCards  = "watch_created_cards"
	settingWatchCardsAddedTo  = "watch_cards_added_to"
)

const (
	defaultNotificationPage = 20
	maxNotificationPage     = 50
)

// notification is an entry of the panel, resolved for the reader: titles come from the database
// at read time, and the reader can read the board (see canReadSQL). Card, Board, Team and
// Actor are null when they are gone or never applied (a due-soon notification has no actor).
type notification struct {
	ID   int64        `json:"id"`
	Kind activityKind `json:"kind"`
	// Reason is why the reader got it, one of the notificationReasons (the enum tag repeats them).
	Reason    notificationReason  `json:"reason" enum:"mention,added,due,chat,watching"`
	IsRead    bool                `json:"is_read"`
	CreatedAt time.Time           `json:"created_at"`
	Actor     *notificationActor  `json:"actor"`
	Card      *notificationTarget `json:"card"`
	Board     *notificationTarget `json:"board"`
	Team      *notificationTarget `json:"team"`
	// ToList is the list a card_moved notification moved the card to.
	ToList *notificationTarget `json:"to_list"`
	// ChannelID is the chat channel of a chat_mentioned or chat_message notification.
	ChannelID *string         `json:"channel_id"`
	Data      json.RawMessage `json:"data"`
}

type notificationActor struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	AvatarColor string    `json:"avatar_color"`
	AvatarURL   *string   `json:"avatar_url"`
	Bot         *botBadge `json:"bot"`
}

type notificationTarget struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Ref is the reference LT-42 of a card; the reader may read the card, as for its title.
	Ref string `json:"ref,omitempty"`
}

// notificationReason is why a user got a notification. The strings are sent to the clients, so
// they never change.
type notificationReason string

const (
	reasonMention  notificationReason = "mention"  // named in a comment or chat message
	reasonAdded    notificationReason = "added"    // added to a card, board or team
	reasonDue      notificationReason = "due"      // a card is due soon
	reasonChat     notificationReason = "chat"     // a chat message they asked to get
	reasonWatching notificationReason = "watching" // anything else on what they watch
)

// notificationReasons are the values of the reason filter besides the empty one.
var notificationReasons = []notificationReason{reasonMention, reasonAdded, reasonDue, reasonChat, reasonWatching}

func (r notificationReason) sql() string { return "'" + string(r) + "'" }

// notificationReasonSQL is the reason of a notification, from its activity row a and its
// recipient n.
var notificationReasonSQL = `CASE WHEN a.kind IN (` + activityCardMemberAdded.sql() + `, ` + activityBoardMemberAdded.sql() + `, ` + activityTeamMemberAdded.sql() + `) THEN ` + reasonAdded.sql() + `
	       WHEN a.kind = ` + activityCardDueSoon.sql() + ` THEN ` + reasonDue.sql() + `
	       WHEN a.kind = ` + activityChatMentioned.sql() + ` OR a.data->'mentioned' @> to_jsonb(n.user_id::text) THEN ` + reasonMention.sql() + `
	       WHEN a.kind = ` + activityChatMessage.sql() + ` THEN ` + reasonChat.sql() + `
	       ELSE ` + reasonWatching.sql() + ` END`

// A row that names something of another board is joined only when the recipient can read that
// board: the activity of a card moves with it, so a list of the board it left (tl) may be one the
// recipient can no longer see.
//
// notificationQuery selects the notifications of the user in $1. It ends in "AND " for
// loadNotifications to append canReadSQL("n.user_id"), the caller's conditions and an ORDER BY.
// The card is the card as it is now, so it is named only to a recipient who can read the board
// it is on now: the notification outlives the card's stay on the board it was written for.
var notificationQuery = `SELECT n.id, a.kind,
	  ` + notificationReasonSQL + `,
	  n.read_at IS NOT NULL, n.created_at,
	  u.id, u.name, u.avatar_color, ` + avatarURLColumn("u.") + `,
	  CASE WHEN ` + cardReadableSQL("c", "n.user_id") + ` THEN c.id END,
	  CASE WHEN ` + cardReadableSQL("c", "n.user_id") + ` THEN c.title END,
	  CASE WHEN ` + cardReadableSQL("c", "n.user_id") + ` THEN ` + cardRefSQL("c") + ` END,
	  b.id, b.title, t.id, t.name, tl.id, tl.title,
	  m.channel_id, a.data
	FROM notifications n
	JOIN activity a ON a.id = n.activity_id
	LEFT JOIN users u ON u.id = a.user_id
	LEFT JOIN cards c ON c.id = a.card_id
	LEFT JOIN boards b ON b.id = a.board_id
	LEFT JOIN teams t ON t.id = a.team_id
	LEFT JOIN lists tl ON a.kind = ` + activityCardMoved.sql() + ` AND tl.id = (a.data->>'to_list_id')::uuid
	  AND ` + boardRoleAtLeastSQL("tl.board_id", "n.user_id", roleReader) + `
	LEFT JOIN chat_messages m ON m.id = a.chat_message_id
	WHERE n.user_id = $1 AND `

// loadNotifications is the one way to read notifications: those of the recipient that they can
// read and that meet the condition, which may use $2 and up for args and ends the statement
// (ORDER BY, LIMIT). The list, the live frame, the push, the summary and the mail digests all
// come through it, so that what is redacted for the recipient is decided in one place: the
// card's title and reference (cardReadableSQL, in the query), the bots as the recipient may know
// them, and the boards a card move names (redactMoveData).
func loadNotifications(ctx context.Context, db querier, recipientID, condition string, args ...any) ([]notification, error) {
	rows, err := db.Query(ctx, notificationQuery+canReadSQL("n.user_id")+` AND `+condition, append([]any{recipientID}, args...)...)
	if err != nil {
		return nil, err
	}
	notifications, err := pgx.CollectRows(rows, scanNotification)
	if err != nil {
		return nil, err
	}
	err = attachBotBadges(ctx, db, &recipientID, notifications, func(n *notification) (string, **botBadge) {
		if n.Actor == nil {
			return "", nil
		}
		return n.Actor.ID, &n.Actor.Bot
	})
	if err != nil {
		return nil, err
	}
	moves := make([]moveEntry, len(notifications))
	for i := range notifications {
		n := &notifications[i]
		moves[i] = moveEntry{kind: string(n.Kind), data: &n.Data}
		if n.Board != nil {
			moves[i].boardID = n.Board.ID
		}
	}
	return notifications, redactMoveData(ctx, db, recipientID, moves)
}

func scanNotification(row pgx.CollectableRow) (notification, error) {
	var n notification
	var actorID, actorName, actorColor, actorAvatarURL, cardID, cardTitle, cardRef, boardID, boardTitle, teamID, teamName, listID, listTitle *string
	err := row.Scan(&n.ID, &n.Kind, &n.Reason, &n.IsRead, &n.CreatedAt, &actorID, &actorName, &actorColor, &actorAvatarURL,
		&cardID, &cardTitle, &cardRef, &boardID, &boardTitle, &teamID, &teamName, &listID, &listTitle, &n.ChannelID, &n.Data)
	if err != nil {
		return n, err
	}
	if actorID != nil {
		n.Actor = &notificationActor{ID: *actorID, Name: *actorName, AvatarColor: *actorColor, AvatarURL: actorAvatarURL}
	}
	target := func(id, title *string) *notificationTarget {
		if id == nil {
			return nil
		}
		return &notificationTarget{ID: *id, Title: *title}
	}
	n.Card, n.Board, n.Team, n.ToList = target(cardID, cardTitle), target(boardID, boardTitle), target(teamID, teamName), target(listID, listTitle)
	if n.Card != nil && cardRef != nil {
		n.Card.Ref = *cardRef
	}
	return n, nil
}

// notificationEvent is the payload on notificationChannel: the user to tell and the new
// notification, by id; the stream loads it for its user.
type notificationEvent struct {
	UserID         string `json:"user_id"`
	NotificationID int64  `json:"notification_id"`
}

// publishNotification never blocks, like publish: it goes to the streams of the recipient.
func (h *hub) publishNotification(e notificationEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.byOwner[e.UserID] {
		h.send(sub, e)
	}
}

// notificationFrame is the data of an `event: notification` frame: the new entry and the
// number of unread ones, so that the bell needs no request.
type notificationFrame struct {
	Unread       int          `json:"unread"`
	Notification notification `json:"notification"`
}

// newNotificationFrame loads the notification for its recipient, or returns nil if they cannot
// read it (any more).
func (s *Server) newNotificationFrame(ctx context.Context, userID string, notificationID int64) (*notificationFrame, error) {
	found, err := loadNotifications(ctx, s.db, userID, `n.id = $2`, notificationID)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	frame := notificationFrame{Notification: found[0]}
	frame.Unread, err = s.unreadCount(ctx, userID)
	return &frame, err
}

func (s *Server) registerNotificationRoutes() {
	s.routeAuthed("GET /api/notifications", s.listNotifications)
	s.routeAuthed("GET /api/notifications/unread-count", s.getUnreadCount)
	s.routeAuthed("POST /api/notifications/read-all", s.markAllNotificationsRead)
	s.routeAuthed("POST /api/notifications/{id}/read", s.markNotificationRead)
	s.routeAuthed("GET /api/me/notification-settings", s.getNotificationSettings)
	s.routeAuthed("PATCH /api/me/notification-settings", s.patchNotificationSettings)
	s.registerWatchRoutes()
}

// listNotifications returns a page of the user's notifications, newest first. `before` is the
// id of the oldest one already loaded.
func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request, me *user) error {
	query := r.URL.Query()
	limit, err := pageLimit(r, defaultNotificationPage, maxNotificationPage)
	if err != nil {
		return err
	}
	before := int64(0)
	if raw := query.Get("before"); raw != "" {
		var err error
		if before, err = strconv.ParseInt(raw, 10, 64); err != nil || before < 1 {
			return badRequest("before must be a notification id")
		}
	}
	reason := notificationReason(query.Get("reason"))
	if reason != "" && !slices.Contains(notificationReasons, reason) {
		return badRequest("reason must be mention, added, due, chat or watching")
	}
	notifications, err := loadNotifications(r.Context(), s.db, me.ID,
		`($2::bigint = 0 OR n.id < $2) AND (NOT $3 OR n.read_at IS NULL)
		   AND ($4 = '' OR `+notificationReasonSQL+` = $4)
		 ORDER BY n.id DESC LIMIT $5`, before, query.Get("unread") == "1", string(reason), limit+1)
	if err != nil {
		return err
	}
	notifications, hasMore := trimPage(notifications, limit)
	page := notificationPage{Notifications: notifications, HasMore: hasMore}
	writeJSON(w, http.StatusOK, page)
	return nil
}

type notificationPage struct {
	Notifications []notification `json:"notifications"`
	HasMore       bool           `json:"has_more"`
}

type unreadCountResponse struct {
	Unread int `json:"unread"`
}

// unreadCount counts what the badge shows: unread notifications the user can still read.
func (s *Server) unreadCount(ctx context.Context, userID string) (int, error) {
	var count int
	err := s.db.QueryRow(ctx,
		`SELECT count(*) FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 AND n.read_at IS NULL AND `+canReadSQL("n.user_id"), userID).Scan(&count)
	return count, err
}

func (s *Server) getUnreadCount(w http.ResponseWriter, r *http.Request, me *user) error {
	count, err := s.unreadCount(r.Context(), me.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, unreadCountResponse{Unread: count})
	return nil
}

func (s *Server) markNotificationRead(w http.ResponseWriter, r *http.Request, me *user) error {
	notificationID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return errNotFound
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(),
			`UPDATE notifications SET read_at = coalesce(read_at, now()) WHERE id = $1 AND user_id = $2`,
			notificationID, me.ID)
		if err == nil && tag.RowsAffected() == 0 {
			return errNotFound
		}
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) markAllNotificationsRead(w http.ResponseWriter, r *http.Request, me *user) error {
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE notifications SET read_at = now() WHERE user_id = $1 AND read_at IS NULL`, me.ID)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// notificationSettings are the user's watching and desktop notification switches. The JSON
// names are the column names of users.
type notificationSettings struct {
	WatchCreatedBoards   bool `json:"watch_created_boards"`
	WatchCreatedCards    bool `json:"watch_created_cards"`
	WatchCardsAddedTo    bool `json:"watch_cards_added_to"`
	BrowserNotifications bool `json:"browser_notifications"`
	BrowserChatMessages  bool `json:"browser_chat_messages"`
	BrowserMentions      bool `json:"browser_mentions"`
	BrowserCardUpdates   bool `json:"browser_card_updates"`
	BrowserAdded         bool `json:"browser_added"`
	BrowserDueSoon       bool `json:"browser_due_soon"`
	BrowserOnlyHidden    bool `json:"browser_only_hidden"`
	// PushShowText says whether push notifications carry the text; off, they only say that there is
	// a new notification.
	PushShowText bool `json:"push_show_text"`
	// The mail copies, see notification_mail.go. MailConfirmed, MailRefused and MailAvailable are
	// read only: whether the address is confirmed, whether refusals of the mail server turned the
	// copies off, and whether the server can send them at all.
	MailNotifications bool `json:"mail_notifications"`
	MailMentions      bool `json:"mail_mentions"`
	MailAdded         bool `json:"mail_added"`
	MailDueSoon       bool `json:"mail_due_soon"`
	MailCardUpdates   bool `json:"mail_card_updates"`
	MailDigestMinutes int  `json:"mail_digest_minutes"`
	MailConfirmed     bool `json:"mail_confirmed"`
	MailRefused       bool `json:"mail_refused"`
	MailAvailable     bool `json:"mail_available"`
	// The summary email, see daily_summary_settings.go. DailySummaryAvailable and
	// DailySummaryZoneValid are read only: whether the server can send summaries, and whether the
	// stored zone is one the database knows (true while there is none).
	DailySummary          bool    `json:"daily_summary"`
	DailySummaryHour      int     `json:"daily_summary_hour"`
	DailySummaryFrequency string  `json:"daily_summary_frequency"`
	DailySummaryWeekday   int     `json:"daily_summary_weekday"`
	DailySummaryTimeZone  *string `json:"daily_summary_time_zone"`
	// DailySummaryBoards are the picked boards that the user is still a member of; they count only
	// while DailySummaryAllBoards is false.
	DailySummaryBoards        []string `json:"daily_summary_boards"`
	DailySummaryAllBoards     bool     `json:"daily_summary_all_boards"`
	DailySummaryAssignedOnly  bool     `json:"daily_summary_assigned_only"`
	DailySummaryOverdue       bool     `json:"daily_summary_overdue"`
	DailySummaryDue           bool     `json:"daily_summary_due"`
	DailySummarySoon          bool     `json:"daily_summary_soon"`
	DailySummarySoonDays      int      `json:"daily_summary_soon_days"`
	DailySummaryChanged       bool     `json:"daily_summary_changed"`
	DailySummaryNotifications bool     `json:"daily_summary_notifications"`
	DailySummaryAvailable     bool     `json:"daily_summary_available"`
	DailySummaryZoneValid     bool     `json:"daily_summary_zone_valid"`
}

type patchNotificationSettingsRequest struct {
	WatchCreatedBoards   *bool `json:"watch_created_boards"`
	WatchCreatedCards    *bool `json:"watch_created_cards"`
	WatchCardsAddedTo    *bool `json:"watch_cards_added_to"`
	BrowserNotifications *bool `json:"browser_notifications"`
	BrowserChatMessages  *bool `json:"browser_chat_messages"`
	BrowserMentions      *bool `json:"browser_mentions"`
	BrowserCardUpdates   *bool `json:"browser_card_updates"`
	BrowserAdded         *bool `json:"browser_added"`
	BrowserDueSoon       *bool `json:"browser_due_soon"`
	BrowserOnlyHidden    *bool `json:"browser_only_hidden"`
	PushShowText         *bool `json:"push_show_text"`
	MailNotifications    *bool `json:"mail_notifications"`
	MailMentions         *bool `json:"mail_mentions"`
	MailAdded            *bool `json:"mail_added"`
	MailDueSoon          *bool `json:"mail_due_soon"`
	MailCardUpdates      *bool `json:"mail_card_updates"`
	MailDigestMinutes    *int  `json:"mail_digest_minutes"`

	DailySummary          *bool   `json:"daily_summary"`
	DailySummaryHour      *int    `json:"daily_summary_hour"`
	DailySummaryFrequency *string `json:"daily_summary_frequency"`
	DailySummaryWeekday   *int    `json:"daily_summary_weekday"`
	DailySummaryTimeZone  *string `json:"daily_summary_time_zone"`
	// DailySummaryBoards replaces the picked boards, see saveDailySummaryContent.
	DailySummaryBoards        *[]string `json:"daily_summary_boards"`
	DailySummaryAllBoards     *bool     `json:"daily_summary_all_boards"`
	DailySummaryAssignedOnly  *bool     `json:"daily_summary_assigned_only"`
	DailySummaryOverdue       *bool     `json:"daily_summary_overdue"`
	DailySummaryDue           *bool     `json:"daily_summary_due"`
	DailySummarySoon          *bool     `json:"daily_summary_soon"`
	DailySummarySoonDays      *int      `json:"daily_summary_soon_days"`
	DailySummaryChanged       *bool     `json:"daily_summary_changed"`
	DailySummaryNotifications *bool     `json:"daily_summary_notifications"`
}

// notificationSettingColumns lists the columns in the field order of the two structs above; the
// read-only mail_confirmed, mail_refused and daily_summary_zone_valid follow them in the first.
var notificationSettingColumns = []string{
	settingWatchCreatedBoards, settingWatchCreatedCards, settingWatchCardsAddedTo,
	"browser_notifications", "browser_chat_messages", "browser_mentions", "browser_card_updates",
	"browser_added", "browser_due_soon", "browser_only_hidden", "push_show_text",
	"mail_notifications", "mail_mentions", "mail_added", "mail_due_soon", "mail_card_updates", "mail_digest_minutes",
	"daily_summary", "daily_summary_hour", "daily_summary_frequency", "daily_summary_weekday", "daily_summary_time_zone",
	"daily_summary_all_boards", "daily_summary_assigned_only", "daily_summary_overdue", "daily_summary_due",
	"daily_summary_soon", "daily_summary_soon_days", "daily_summary_changed", "daily_summary_notifications",
}

// notificationSettingSelect is what the responses read: the columns and the state of the address.
var notificationSettingSelect = strings.Join(notificationSettingColumns, ", ") + ", " + mailConfirmedSQL + ", " + mailRefusedSQL + ", " + dailySummaryZoneValidSQL

func (n *notificationSettings) fields() []any {
	return []any{
		&n.WatchCreatedBoards, &n.WatchCreatedCards, &n.WatchCardsAddedTo,
		&n.BrowserNotifications, &n.BrowserChatMessages, &n.BrowserMentions, &n.BrowserCardUpdates,
		&n.BrowserAdded, &n.BrowserDueSoon, &n.BrowserOnlyHidden, &n.PushShowText,
		&n.MailNotifications, &n.MailMentions, &n.MailAdded, &n.MailDueSoon, &n.MailCardUpdates, &n.MailDigestMinutes,
		&n.DailySummary, &n.DailySummaryHour, &n.DailySummaryFrequency, &n.DailySummaryWeekday, &n.DailySummaryTimeZone,
		&n.DailySummaryAllBoards, &n.DailySummaryAssignedOnly, &n.DailySummaryOverdue, &n.DailySummaryDue,
		&n.DailySummarySoon, &n.DailySummarySoonDays, &n.DailySummaryChanged, &n.DailySummaryNotifications,
	}
}

// selectedFields are the targets of a query of notificationSettingSelect.
func (n *notificationSettings) selectedFields() []any {
	return append(n.fields(), &n.MailConfirmed, &n.MailRefused, &n.DailySummaryZoneValid)
}

func (p *patchNotificationSettingsRequest) fields() []any {
	return []any{
		p.WatchCreatedBoards, p.WatchCreatedCards, p.WatchCardsAddedTo,
		p.BrowserNotifications, p.BrowserChatMessages, p.BrowserMentions, p.BrowserCardUpdates,
		p.BrowserAdded, p.BrowserDueSoon, p.BrowserOnlyHidden, p.PushShowText,
		p.MailNotifications, p.MailMentions, p.MailAdded, p.MailDueSoon, p.MailCardUpdates, p.MailDigestMinutes,
		p.DailySummary, p.DailySummaryHour, p.DailySummaryFrequency, p.DailySummaryWeekday, p.DailySummaryTimeZone,
		p.DailySummaryAllBoards, p.DailySummaryAssignedOnly, p.DailySummaryOverdue, p.DailySummaryDue,
		p.DailySummarySoon, p.DailySummarySoonDays, p.DailySummaryChanged, p.DailySummaryNotifications,
	}
}

// completeSettings sets the fields that are not columns of the user: what the server can send at
// all, and the boards of the summary.
func (s *Server) completeSettings(ctx context.Context, userID string, settings *notificationSettings) error {
	var err error
	if settings.MailAvailable, err = s.mailCopiesAreAvailable(ctx); err != nil {
		return err
	}
	if settings.DailySummaryAvailable, err = s.dailySummaryIsAvailable(ctx); err != nil {
		return err
	}
	settings.DailySummaryBoards, err = s.dailySummaryBoardIDs(ctx, userID)
	return err
}

func (s *Server) getNotificationSettings(w http.ResponseWriter, r *http.Request, me *user) error {
	var settings notificationSettings
	err := s.db.QueryRow(r.Context(),
		`SELECT `+notificationSettingSelect+` FROM users WHERE id = $1`, me.ID).
		Scan(settings.selectedFields()...)
	if err == nil {
		err = s.completeSettings(r.Context(), me.ID, &settings)
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, settings)
	return nil
}

func (s *Server) patchNotificationSettings(w http.ResponseWriter, r *http.Request, me *user) error {
	var body patchNotificationSettingsRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if err := body.validateMail(authOf(r.Context())); err != nil {
		return err
	}
	if err := s.validateDailySummary(r.Context(), authOf(r.Context()), body); err != nil {
		return err
	}
	isTurningMailOn := body.MailNotifications != nil && *body.MailNotifications
	isTurningSummaryOn := body.DailySummary != nil && *body.DailySummary
	var m *mailer
	if isTurningMailOn || isTurningSummaryOn {
		var err error
		if m, err = s.requireMailer(r.Context()); err != nil {
			return err
		}
	}
	assignments := make([]string, len(notificationSettingColumns))
	for i, column := range notificationSettingColumns {
		assignments[i] = fmt.Sprintf("%s = coalesce($%d, %s)", column, i+2, column)
	}
	summaryColumn := slices.Index(notificationSettingColumns, "daily_summary")
	assignments = append(assignments, mailTurnedOnAssignments(slices.Index(notificationSettingColumns, "mail_notifications")+2, summaryColumn+2)...)
	var settings notificationSettings
	// Turning the summary on with an address that is not confirmed stores the rest of the patch (the
	// hour, the boards and so on are worth keeping), leaves the switch off and mails the link.
	isSummaryUnconfirmed := false
	err := s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		args := body.fields()
		isSummaryUnconfirmed = false
		if isTurningMailOn {
			if err := requireConfirmedMailAddress(r.Context(), tx, me.ID); err != nil {
				return err
			}
		}
		if isTurningSummaryOn {
			if err := requireSummaryZone(r.Context(), tx, me.ID, body.DailySummaryTimeZone); err != nil {
				return err
			}
			err := requireConfirmedMailAddress(r.Context(), tx, me.ID)
			if errors.Is(err, errMailAddressUnconfirmed) {
				isSummaryUnconfirmed = true
				args[summaryColumn] = (*bool)(nil)
			} else if err != nil {
				return err
			}
		}
		err := tx.QueryRow(r.Context(),
			`UPDATE users SET `+strings.Join(assignments, ", ")+` WHERE id = $1 RETURNING `+notificationSettingSelect,
			append([]any{me.ID}, args...)...).
			Scan(settings.selectedFields()...)
		if err != nil {
			return err
		}
		return s.saveDailySummaryContent(r.Context(), tx, me.ID, body, settings)
	})
	if errors.Is(err, errMailAddressUnconfirmed) {
		return s.answerWithMailConfirmation(w, r, m, me.ID, confirmForCopies)
	}
	if err == nil && isSummaryUnconfirmed {
		return s.answerWithMailConfirmation(w, r, m, me.ID, confirmForSummary)
	}
	if err == nil {
		err = s.completeSettings(r.Context(), me.ID, &settings)
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, settings)
	return nil
}
