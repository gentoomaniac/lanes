package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// The sections of the personal data export. A new section is a struct with json and db tags, a
// query keyed by the person ($1) and a line in personalExport.stream.

// exportedUserColumns are the columns of users that the export holds, each with the select
// expression that reads it. exportLeftOutUserColumns are the others, with the reason. The guard
// test fails for a column that is in neither, so a new personal column cannot be forgotten.
var exportedUserColumns = map[string]string{
	"id": "id", "email": "email", "name": "name", "avatar_color": "avatar_color", "created_at": "created_at",
	"is_admin": "is_admin", "admin_from_groups": "admin_from_groups",
	"password_hash": hasPasswordSQL + " AS has_password", "avatar_key": "avatar_key IS NOT NULL AS has_avatar",
	"last_login_at": "last_login_at", "last_active_at": "last_active_at", "storage_limit_mb": "storage_limit_mb",

	"theme": "theme", "color_theme": "color_theme", "use_board_themes": "use_board_themes",
	"show_board_backgrounds": "show_board_backgrounds", "show_link_previews": "show_link_previews",
	"push_show_text": "push_show_text", "cards_table": "cards_table",

	"watch_created_boards": "watch_created_boards", "watch_created_cards": "watch_created_cards",
	"watch_cards_added_to":  "watch_cards_added_to",
	"browser_notifications": "browser_notifications", "browser_chat_messages": "browser_chat_messages",
	"browser_mentions": "browser_mentions", "browser_card_updates": "browser_card_updates",
	"browser_added": "browser_added", "browser_due_soon": "browser_due_soon", "browser_only_hidden": "browser_only_hidden",

	"mail_notifications": "mail_notifications", "mail_mentions": "mail_mentions", "mail_added": "mail_added",
	"mail_due_soon": "mail_due_soon", "mail_card_updates": "mail_card_updates",
	"mail_digest_minutes": "mail_digest_minutes", "confirmed_email": "confirmed_email",

	"daily_summary": "daily_summary", "daily_summary_hour": "daily_summary_hour",
	"daily_summary_frequency": "daily_summary_frequency", "daily_summary_weekday": "daily_summary_weekday",
	"daily_summary_time_zone": "daily_summary_time_zone", "daily_summary_all_boards": "daily_summary_all_boards",
	"daily_summary_assigned_only": "daily_summary_assigned_only", "daily_summary_overdue": "daily_summary_overdue",
	"daily_summary_due": "daily_summary_due", "daily_summary_soon": "daily_summary_soon",
	"daily_summary_changed": "daily_summary_changed", "daily_summary_notifications": "daily_summary_notifications",
	"daily_summary_soon_days": "daily_summary_soon_days",
}

var exportLeftOutUserColumns = map[string]string{
	"must_change_password":               "a transient state of the login",
	"deactivated":                        "always false for a person who can export",
	"avatar_updated_at":                  "internal cache marker of the picture",
	"is_bot":                             "always false for a person; bots have no session",
	"bot_owner_user_id":                  "bots are other accounts",
	"bot_owner_team_id":                  "bots are other accounts",
	"bot_admin_disabled":                 "bots are other accounts",
	"bot_deleted":                        "bots are other accounts",
	"notification_mail_since":            "internal counter of the mail copies",
	"notification_mail_last_at":          "internal counter of the mail copies",
	"notification_mail_refusals":         "internal counter of the mail copies",
	"notification_mail_first_refusal_at": "internal counter of the mail copies",
	"notification_mail_retry_at":         "internal counter of the mail copies",
	"notification_mail_refused_at":       "internal counter of the mail copies",
	"admin_grant_generation":             "internal counter",
	"daily_summary_last_at":              "internal schedule state",
	"daily_summary_last_date":            "internal schedule state",
	"daily_summary_retry_at":             "internal schedule state",
}

// exportUserRefs name every column that refers to a user and says whether the export holds what
// it points to; the guard test reads them against the foreign keys of the schema.
var exportedUserRefs = map[string]string{
	"api_tokens.user_id":           "api_tokens",
	"audit_log.actor_id":           "audit",
	"board_members.user_id":        "board_memberships",
	"boards.owner_user_id":         "owned_boards",
	"chat_messages.user_id":        "chat_messages",
	"comments.user_id":             "comments",
	"daily_summary_boards.user_id": "account.daily_summary_board_ids",
	"external_identities.user_id":  "linked_logins",
	"notifications.user_id":        "notifications",
	"push_subscriptions.user_id":   "push_devices",
	"sessions.user_id":             "sessions",
	"team_members.user_id":         "teams",
}

var exportLeftOutUserRefs = map[string]string{
	"activity.user_id":                  "board and team activity is content of the board",
	"attachments.uploaded_by":           "files are content of the board",
	"background_photos.owner_user_id":   "files",
	"background_photos.uploaded_by":     "files",
	"board_stars.user_id":               "board list state",
	"board_visits.user_id":              "board list state",
	"boards.created_by":                 "the board belongs to its owner",
	"card_links.created_by":             "cards are content of the board",
	"card_members.user_id":              "cards are content of the board",
	"cards.created_by":                  "cards are content of the board",
	"chat_files.uploaded_by":            "files are content of the board",
	"chat_reads.user_id":                "read positions",
	"invites.created_by":                "the invite secrets and addresses are not stored",
	"list_automation_actions.user_id":   "automation is content of the board",
	"list_automations.created_by":       "automation is content of the board",
	"list_automations.updated_by":       "automation is content of the board",
	"list_cleanups.created_by":          "automation is content of the board",
	"list_cleanups.updated_by":          "automation is content of the board",
	"notification_deliveries.user_id":   "delivery bookkeeping",
	"email_confirmations.user_id":       "pending confirmation secrets",
	"oidc_group_exclusions.user_id":     "internal sync state",
	"oidc_logins.user_id":               "login flow secrets",
	"password_resets.user_id":           "reset secrets",
	"push_endpoint_tombstones.user_id":  "push endpoints",
	"push_subscription_aliases.user_id": "push endpoints",
	"reactions.user_id":                 "reactions are content of the board",
	"server_settings.updated_by":        "instance settings",
	"trello_connect_states.user_id":     "secrets of the Trello link",
	"trello_connections.user_id":        "the Trello token",
	"trello_imports.user_id":            "import jobs",
	"user_two_factor.user_id":           "the sealed secret is never exported; the account reports only whether two-step is on",
	"two_factor_recovery_codes.user_id": "hashes of the recovery codes",
	"login_challenges.user_id":          "login flow secrets",
	"users.bot_owner_user_id":           "bots are other accounts",
	"watches.user_id":                   "subscriptions to objects of boards",
}

// exportTime is a time that is written in UTC, whatever the time zone of the server is.
type exportTime struct{ time.Time }

// ScanTimestamptz is how pgx reads a timestamptz into it.
func (t *exportTime) ScanTimestamptz(value pgtype.Timestamptz) error {
	if !value.Valid {
		return errors.New("a time that is NULL or infinite")
	}
	t.Time = value.Time.UTC()
	return nil
}

// exportUserRow is the person's row of users as the export reads it.
type exportUserRow struct {
	ID                        string      `db:"id"`
	Email                     string      `db:"email"`
	Name                      string      `db:"name"`
	AvatarColor               string      `db:"avatar_color"`
	CreatedAt                 exportTime  `db:"created_at"`
	IsAdmin                   bool        `db:"is_admin"`
	AdminFromGroups           bool        `db:"admin_from_groups"`
	HasPassword               bool        `db:"has_password"`
	HasAvatar                 bool        `db:"has_avatar"`
	LastLoginAt               *exportTime `db:"last_login_at"`
	LastActiveAt              *exportTime `db:"last_active_at"`
	StorageLimitMB            *int        `db:"storage_limit_mb"`
	Theme                     string      `db:"theme"`
	ColorTheme                string      `db:"color_theme"`
	UseBoardThemes            bool        `db:"use_board_themes"`
	ShowBoardBackgrounds      bool        `db:"show_board_backgrounds"`
	ShowLinkPreviews          bool        `db:"show_link_previews"`
	PushShowText              bool        `db:"push_show_text"`
	CardsTable                string      `db:"cards_table"`
	WatchCreatedBoards        bool        `db:"watch_created_boards"`
	WatchCreatedCards         bool        `db:"watch_created_cards"`
	WatchCardsAddedTo         bool        `db:"watch_cards_added_to"`
	BrowserNotifications      bool        `db:"browser_notifications"`
	BrowserChatMessages       bool        `db:"browser_chat_messages"`
	BrowserMentions           bool        `db:"browser_mentions"`
	BrowserCardUpdates        bool        `db:"browser_card_updates"`
	BrowserAdded              bool        `db:"browser_added"`
	BrowserDueSoon            bool        `db:"browser_due_soon"`
	BrowserOnlyHidden         bool        `db:"browser_only_hidden"`
	MailNotifications         bool        `db:"mail_notifications"`
	MailMentions              bool        `db:"mail_mentions"`
	MailAdded                 bool        `db:"mail_added"`
	MailDueSoon               bool        `db:"mail_due_soon"`
	MailCardUpdates           bool        `db:"mail_card_updates"`
	MailDigestMinutes         int         `db:"mail_digest_minutes"`
	ConfirmedEmail            *string     `db:"confirmed_email"`
	DailySummary              bool        `db:"daily_summary"`
	DailySummaryHour          int         `db:"daily_summary_hour"`
	DailySummaryFrequency     string      `db:"daily_summary_frequency"`
	DailySummaryWeekday       int         `db:"daily_summary_weekday"`
	DailySummaryTimeZone      *string     `db:"daily_summary_time_zone"`
	DailySummaryAllBoards     bool        `db:"daily_summary_all_boards"`
	DailySummaryAssignedOnly  bool        `db:"daily_summary_assigned_only"`
	DailySummaryOverdue       bool        `db:"daily_summary_overdue"`
	DailySummaryDue           bool        `db:"daily_summary_due"`
	DailySummarySoon          bool        `db:"daily_summary_soon"`
	DailySummaryChanged       bool        `db:"daily_summary_changed"`
	DailySummaryNotifications bool        `db:"daily_summary_notifications"`
	DailySummarySoonDays      int         `db:"daily_summary_soon_days"`
}

type exportAccount struct {
	ID                 string          `json:"id"`
	Email              string          `json:"email"`
	Name               string          `json:"name"`
	CreatedAt          exportTime      `json:"created_at"`
	LastLoginAt        *exportTime     `json:"last_login_at"`
	LastActiveAt       *exportTime     `json:"last_active_at"`
	IsInstanceAdmin    bool            `json:"is_instance_admin"`
	AdminFromSSOGroups bool            `json:"admin_from_sso_groups"`
	HasPassword        bool            `json:"has_password"`
	AvatarColor        string          `json:"avatar_color"`
	HasAvatar          bool            `json:"has_avatar"`
	StorageLimitMB     *int            `json:"storage_limit_mb"`
	TwoFactor          exportTwoFactor `json:"two_factor"`
}

// exportTwoFactor says whether the second login step is on and how many recovery codes are left;
// never the secret or a code.
type exportTwoFactor struct {
	Enabled           bool `json:"enabled"`
	RecoveryCodesLeft int  `json:"recovery_codes_left"`
}

type exportSettings struct {
	Theme                string              `json:"theme"`
	ColorTheme           string              `json:"color_theme"`
	UseBoardThemes       bool                `json:"use_board_themes"`
	ShowBoardBackgrounds bool                `json:"show_board_backgrounds"`
	ShowLinkPreviews     bool                `json:"show_link_previews"`
	PushShowText         bool                `json:"push_show_text"`
	CardsTable           string              `json:"cards_table"`
	Notifications        exportNotifications `json:"notifications"`
	MailCopies           exportMailCopies    `json:"mail_copies"`
	DailySummary         exportDailySummary  `json:"daily_summary"`
}

type exportNotifications struct {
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
}

type exportMailCopies struct {
	Notifications  bool    `json:"mail_notifications"`
	Mentions       bool    `json:"mail_mentions"`
	Added          bool    `json:"mail_added"`
	DueSoon        bool    `json:"mail_due_soon"`
	CardUpdates    bool    `json:"mail_card_updates"`
	DigestMinutes  int     `json:"mail_digest_minutes"`
	ConfirmedEmail *string `json:"confirmed_email"`
}

type exportDailySummary struct {
	Enabled       bool     `json:"enabled"`
	Hour          int      `json:"hour"`
	Frequency     string   `json:"frequency"`
	Weekday       int      `json:"weekday"`
	TimeZone      *string  `json:"time_zone"`
	AllBoards     bool     `json:"all_boards"`
	BoardIDs      []string `json:"board_ids"`
	AssignedOnly  bool     `json:"assigned_only"`
	Overdue       bool     `json:"overdue"`
	Due           bool     `json:"due"`
	Soon          bool     `json:"soon"`
	Changed       bool     `json:"changed"`
	Notifications bool     `json:"notifications"`
	SoonDays      int      `json:"soon_days"`
}

// account writes the account and the settings of the person: the two members that come from the
// one row of users.
func (x *personalExport) account(ctx context.Context) error {
	columns := make([]string, 0, len(exportedUserColumns))
	for _, expression := range exportedUserColumns {
		columns = append(columns, expression)
	}
	slices.Sort(columns)
	rows, err := x.tx.Query(ctx, `SELECT `+strings.Join(columns, ", ")+` FROM users WHERE id = $1`, x.me.ID)
	if err != nil {
		return err
	}
	row, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[exportUserRow])
	if err != nil {
		return err
	}
	// Only the boards the person is still a member of: a board they left is not theirs to name.
	boardRows, err := x.tx.Query(ctx,
		`SELECT d.board_id FROM daily_summary_boards d JOIN boards b ON b.id = d.board_id
		 WHERE d.user_id = $1 AND b.kind = 'board' AND `+isMemberOfBoard+` ORDER BY d.board_id`, x.me.ID)
	if err != nil {
		return err
	}
	boardIDs, err := pgx.CollectRows(boardRows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if boardIDs == nil {
		boardIDs = []string{}
	}

	var twoFactor exportTwoFactor
	err = x.tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM user_two_factor WHERE user_id = $1 AND enabled_at IS NOT NULL)`, x.me.ID).Scan(&twoFactor.Enabled)
	if err != nil {
		return err
	}
	if twoFactor.Enabled {
		err = x.tx.QueryRow(ctx, `SELECT count(*) FROM two_factor_recovery_codes WHERE user_id = $1 AND used_at IS NULL`, x.me.ID).Scan(&twoFactor.RecoveryCodesLeft)
		if err != nil {
			return err
		}
	}

	account := exportAccount{
		ID: row.ID, Email: row.Email, Name: row.Name, CreatedAt: row.CreatedAt,
		LastLoginAt: row.LastLoginAt, LastActiveAt: row.LastActiveAt, IsInstanceAdmin: row.IsAdmin,
		AdminFromSSOGroups: row.AdminFromGroups, HasPassword: row.HasPassword, AvatarColor: row.AvatarColor,
		HasAvatar: row.HasAvatar, StorageLimitMB: row.StorageLimitMB, TwoFactor: twoFactor,
	}
	settings := exportSettings{
		Theme: row.Theme, ColorTheme: row.ColorTheme, UseBoardThemes: row.UseBoardThemes,
		ShowBoardBackgrounds: row.ShowBoardBackgrounds, ShowLinkPreviews: row.ShowLinkPreviews,
		PushShowText: row.PushShowText, CardsTable: row.CardsTable,
		Notifications: exportNotifications{
			WatchCreatedBoards: row.WatchCreatedBoards, WatchCreatedCards: row.WatchCreatedCards,
			WatchCardsAddedTo: row.WatchCardsAddedTo, BrowserNotifications: row.BrowserNotifications,
			BrowserChatMessages: row.BrowserChatMessages, BrowserMentions: row.BrowserMentions,
			BrowserCardUpdates: row.BrowserCardUpdates, BrowserAdded: row.BrowserAdded,
			BrowserDueSoon: row.BrowserDueSoon, BrowserOnlyHidden: row.BrowserOnlyHidden,
		},
		MailCopies: exportMailCopies{
			Notifications: row.MailNotifications, Mentions: row.MailMentions, Added: row.MailAdded,
			DueSoon: row.MailDueSoon, CardUpdates: row.MailCardUpdates, DigestMinutes: row.MailDigestMinutes,
			ConfirmedEmail: row.ConfirmedEmail,
		},
		DailySummary: exportDailySummary{
			Enabled: row.DailySummary, Hour: row.DailySummaryHour, Frequency: row.DailySummaryFrequency,
			Weekday: row.DailySummaryWeekday, TimeZone: row.DailySummaryTimeZone, AllBoards: row.DailySummaryAllBoards,
			BoardIDs: boardIDs, AssignedOnly: row.DailySummaryAssignedOnly, Overdue: row.DailySummaryOverdue,
			Due: row.DailySummaryDue, Soon: row.DailySummarySoon, Changed: row.DailySummaryChanged,
			Notifications: row.DailySummaryNotifications, SoonDays: row.DailySummarySoonDays,
		},
	}
	if err := x.out.field("account", account); err != nil {
		return err
	}
	return x.out.field("settings", settings)
}

type exportLinkedLogin struct {
	Provider    string     `json:"provider" db:"provider"`
	Email       string     `json:"email" db:"email"`
	CreatedAt   exportTime `json:"created_at" db:"created_at"`
	LastLoginAt exportTime `json:"last_login_at" db:"last_login_at"`
}

// linkedLogins never holds the subject or the issuer that identify the person at the provider.
func (x *personalExport) linkedLogins(ctx context.Context) error {
	return exportedRows(ctx, x, "linked_logins", 0,
		`SELECT provider, email, created_at, last_login_at FROM external_identities WHERE user_id = $1 ORDER BY created_at, provider`,
		pgx.RowToStructByName[exportLinkedLogin], x.me.ID)
}

type exportPushDevice struct {
	Label         string      `json:"label" db:"label"`
	CreatedAt     exportTime  `json:"created_at" db:"created_at"`
	LastSuccessAt *exportTime `json:"last_success_at" db:"last_success_at"`
}

// pushDevices never holds the endpoint or the keys: they let whoever has them push to the device.
func (x *personalExport) pushDevices(ctx context.Context) error {
	return exportedRows(ctx, x, "push_devices", 0,
		`SELECT label, created_at, last_success_at FROM push_subscriptions WHERE user_id = $1 ORDER BY created_at, id`,
		pgx.RowToStructByName[exportPushDevice], x.me.ID)
}

type exportTeam struct {
	TeamID        string `json:"team_id" db:"team_id"`
	Name          string `json:"name" db:"name"`
	Role          string `json:"role" db:"role"`
	FromSSOGroups bool   `json:"from_sso_groups" db:"from_sso_groups"`
}

// teams is the person's own role per team and no member list: the other members' names and
// emails are theirs.
func (x *personalExport) teams(ctx context.Context) error {
	return exportedRows(ctx, x, "teams", 0,
		`SELECT t.id AS team_id, t.name, tm.role, tm.oidc_granted AS from_sso_groups
		 FROM team_members tm JOIN teams t ON t.id = tm.team_id WHERE tm.user_id = $1 ORDER BY lower(t.name), t.id`,
		pgx.RowToStructByName[exportTeam], x.me.ID)
}

type exportBoardMembership struct {
	BoardID string `json:"board_id"`
	Title   string `json:"title"`
	Role    string `json:"role"`
	Via     string `json:"via"`
}

// boardMemberships are the boards the person is a member of now, with their own role. A board they
// lost access to is absent because the membership is; no member lists, no other roles.
func (x *personalExport) boardMemberships(ctx context.Context) error {
	return exportedRows(ctx, x, "board_memberships", 0,
		`SELECT b.id, b.title, board_access_level(b.id, $1),
		        CASE WHEN b.owner_user_id = $1 THEN 'owner'
		             WHEN EXISTS (SELECT 1 FROM board_members bm WHERE bm.board_id = b.id AND bm.user_id = $1) THEN 'direct'
		             ELSE 'team' END
		 FROM boards b WHERE b.kind = 'board' AND `+isMemberOfBoard+` ORDER BY lower(b.title), b.id`,
		func(row pgx.CollectableRow) (exportBoardMembership, error) {
			var membership exportBoardMembership
			var level int
			err := row.Scan(&membership.BoardID, &membership.Title, &level, &membership.Via)
			membership.Role = boardRole(level).String()
			return membership, err
		}, x.me.ID)
}

type exportOwnedBoard struct {
	BoardID    string     `json:"board_id" db:"board_id"`
	Title      string     `json:"title" db:"title"`
	CreatedAt  exportTime `json:"created_at" db:"created_at"`
	Visibility string     `json:"visibility" db:"visibility"`
}

// ownedBoards are the personal boards of the person. Their inbox is not a board here.
func (x *personalExport) ownedBoards(ctx context.Context) error {
	return exportedRows(ctx, x, "owned_boards", 0,
		`SELECT id AS board_id, title, created_at, visibility FROM boards
		 WHERE owner_user_id = $1 AND kind = 'board' ORDER BY created_at, id`,
		pgx.RowToStructByName[exportOwnedBoard], x.me.ID)
}

type exportComment struct {
	ID        string      `json:"id" db:"id"`
	BoardID   string      `json:"board_id" db:"board_id"`
	CardID    string      `json:"card_id" db:"card_id"`
	Body      string      `json:"body" db:"body"`
	CreatedAt exportTime  `json:"created_at" db:"created_at"`
	EditedAt  *exportTime `json:"edited_at" db:"edited_at"`
}

// comments are what the person wrote on boards they can read now. The card title is not copied:
// it is somebody's content. What they wrote on a board they lost access to stays out, since the
// text may quote what they can no longer read.
func (x *personalExport) comments(ctx context.Context) error {
	return exportedRows(ctx, x, "comments", x.s.exportLimits.ExportRowCap,
		`SELECT c.id, k.board_id, c.card_id, c.body, c.created_at, c.edited_at
		 FROM comments c JOIN cards k ON k.id = c.card_id JOIN boards b ON b.id = k.board_id
		 WHERE c.user_id = $1 AND b.kind = 'board' AND `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleReader)+`
		 ORDER BY c.created_at DESC, c.id DESC`,
		pgx.RowToStructByName[exportComment], x.me.ID)
}

type exportChatMessage struct {
	ID        string      `json:"id"`
	BoardID   *string     `json:"board_id"`
	TeamID    *string     `json:"team_id"`
	ChannelID string      `json:"channel_id"`
	ThreadOf  *string     `json:"thread_of"`
	Body      *string     `json:"body"`
	CreatedAt exportTime  `json:"created_at"`
	EditedAt  *exportTime `json:"edited_at"`
	Deleted   bool        `json:"deleted"`
}

// chatMessages are what the person wrote in channels they can read now (the rule of canReadSQL
// and channelsSQL). A deleted message is listed without its text, as the API shows it.
func (x *personalExport) chatMessages(ctx context.Context) error {
	return exportedRows(ctx, x, "chat_messages", x.s.exportLimits.ExportRowCap,
		`SELECT m.id, ch.board_id, ch.team_id, m.channel_id, m.parent_id,
		        CASE WHEN m.deleted_at IS NULL THEN m.body END, m.created_at, m.edited_at, m.deleted_at IS NOT NULL
		 FROM chat_messages m JOIN chat_channels ch ON ch.id = m.channel_id
		 WHERE m.user_id = $1 AND (
		   EXISTS (SELECT 1 FROM team_members tm WHERE tm.user_id = $1 AND tm.team_id = ch.team_id)
		   OR (ch.board_id IS NOT NULL AND `+boardRoleAtLeastSQL("ch.board_id", "$1::uuid", roleViewer)+`))
		 ORDER BY m.created_at DESC, m.id DESC`,
		func(row pgx.CollectableRow) (exportChatMessage, error) {
			var message exportChatMessage
			err := row.Scan(&message.ID, &message.BoardID, &message.TeamID, &message.ChannelID, &message.ThreadOf,
				&message.Body, &message.CreatedAt, &message.EditedAt, &message.Deleted)
			return message, err
		}, x.me.ID)
}

type exportNotification struct {
	ID        int64       `json:"id" db:"id"`
	Kind      string      `json:"kind" db:"kind"`
	BoardID   *string     `json:"board_id" db:"board_id"`
	CardID    *string     `json:"card_id" db:"card_id"`
	CreatedAt exportTime  `json:"created_at" db:"created_at"`
	ReadAt    *exportTime `json:"read_at" db:"read_at"`
}

// notifications are the person's rows that they can still read: kind, ids and times. Not the
// text of the activity, which holds other people's words and card titles.
func (x *personalExport) notifications(ctx context.Context) error {
	return exportedRows(ctx, x, "notifications", x.s.exportLimits.ExportRowCap,
		`SELECT n.id, a.kind, a.board_id, a.card_id, n.created_at, n.read_at
		 FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 AND `+canReadSQL("$1::uuid")+`
		 ORDER BY n.id DESC`,
		pgx.RowToStructByName[exportNotification], x.me.ID)
}

// audit writes the audit rows about the account through the allow-list of personal_export_audit.go.
// The kinds are selected in SQL per side, so the row cap counts rows that are written.
func (x *personalExport) audit(ctx context.Context) error {
	var actorKinds, targetKinds []string
	for kind, rule := range exportAuditKinds {
		if rule.asActor != nil {
			actorKinds = append(actorKinds, kind)
		}
		if rule.asTarget != nil {
			targetKinds = append(targetKinds, kind)
		}
	}
	return exportedRows(ctx, x, "audit", x.s.exportLimits.ExportAuditRowCap,
		`SELECT at, actor_id, actor_kind, address, kind, target_type, target_id, details FROM audit_log
		 WHERE (actor_id = $1::uuid AND kind = ANY($2))
		    OR (target_type = 'user' AND target_id = $1::uuid::text AND actor_id IS DISTINCT FROM $1::uuid AND kind = ANY($3))
		 ORDER BY at DESC, id DESC`,
		func(row pgx.CollectableRow) (exportedAudit, error) {
			var stored storedAudit
			err := row.Scan(&stored.at, &stored.actorID, &stored.actorKind, &stored.address, &stored.kind,
				&stored.targetType, &stored.targetID, &stored.details)
			if err != nil {
				return exportedAudit{}, err
			}
			exported, _ := exportAuditRow(stored, x.me.ID) // the query selected only kinds that have a side
			return exported, nil
		}, x.me.ID, actorKinds, targetKinds)
}

type exportAPIToken struct {
	Name       string      `json:"name" db:"name"`
	Scope      string      `json:"scope" db:"scope"`
	CreatedAt  exportTime  `json:"created_at" db:"created_at"`
	ExpiresAt  *exportTime `json:"expires_at" db:"expires_at"`
	LastUsedAt *exportTime `json:"last_used_at" db:"last_used_at"`
	RevokedAt  *exportTime `json:"revoked_at" db:"revoked_at"`
}

// apiTokens never holds the secret, the hash or the prefix. Bots are other accounts: their tokens
// are not listed.
func (x *personalExport) apiTokens(ctx context.Context) error {
	return exportedRows(ctx, x, "api_tokens", 0,
		`SELECT name, scope, created_at, expires_at, last_used_at, revoked_at FROM api_tokens
		 WHERE user_id = $1 ORDER BY created_at DESC, id`,
		pgx.RowToStructByName[exportAPIToken], x.me.ID)
}

type exportSession struct {
	Device     string      `json:"device" db:"device"`
	CreatedIP  string      `json:"created_ip" db:"created_ip"`
	LastIP     string      `json:"last_ip" db:"last_ip"`
	AuthMethod string      `json:"auth_method" db:"auth_method"`
	CreatedAt  exportTime  `json:"created_at" db:"created_at"`
	LastUsedAt *exportTime `json:"last_used_at" db:"last_used_at"`
}

// sessions are the live sessions as the person sees them on the Security page: no secrets, no ids.
func (x *personalExport) sessions(ctx context.Context) error {
	return exportedRows(ctx, x, "sessions", 0,
		`SELECT device, created_ip, last_ip, auth_method, created_at, last_used_at FROM sessions
		 WHERE user_id = $1 AND expires_at > now() ORDER BY coalesce(last_used_at, created_at) DESC, id DESC`,
		pgx.RowToStructByName[exportSession], x.me.ID)
}
