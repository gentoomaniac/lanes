package api

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/mail/templates"
)

// What the summary email says, see "Content" in docs/design.md. It is a pull of the state at send
// time, built per user in one read-only transaction, so that the sections agree with each other
// and nothing is cached between runs.

const (
	// dailySummaryCardsPerSection caps each section of cards; the rest is counted ("and N more").
	dailySummaryCardsPerSection = 50
	dailySummaryNotifications   = 10
	// dailySummaryNotificationCount is what the count of unread notifications stops at ("1000+").
	dailySummaryNotificationCount = 1000
	dailySummaryChangedMaxAge     = 7 * 24 * time.Hour
	dailySummaryFirstChangedAge   = 24 * time.Hour

	// A summary is built within this long, in all, and no statement of it runs longer than the
	// statement timeout: a shared board with a long history must not keep the database busy for
	// every recipient. A recipient whose summary is too slow gets none that day.
	dailySummaryBuildTimeout     = 30 * time.Second
	dailySummaryStatementTimeout = 10 * time.Second
)

// errSummaryTooSlow says that a summary could not be built within its limits.
var errSummaryTooSlow = errors.New("the summary took too long to build")

// summaryBuildSettings are the limits of a build, zero for the defaults, and a seam for tests.
type summaryBuildSettings struct {
	timeout, statementTimeout time.Duration
	// afterBuild runs between the build and the check right before sending; only tests set it, to
	// change the world in that window.
	afterBuild func()
}

func (b summaryBuildSettings) limits() (timeout, statementTimeout time.Duration) {
	timeout, statementTimeout = dailySummaryBuildTimeout, dailySummaryStatementTimeout
	if b.timeout > 0 {
		timeout = b.timeout
	}
	if b.statementTimeout > 0 {
		statementTimeout = b.statementTimeout
	}
	return timeout, statementTimeout
}

// slowOrError turns the end of a deadline or of a statement timeout (57014, query_canceled) into
// errSummaryTooSlow, and leaves any other error as it is.
func slowOrError(err error) error {
	var pgErr *pgconn.PgError
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &pgErr) && pgErr.Code == "57014") {
		return errSummaryTooSlow
	}
	return err
}

// beginSummaryRead opens a read-only transaction whose statements are bounded by the statement timeout.
func (s *Server) beginSummaryRead(ctx context.Context, level pgx.TxIsoLevel) (pgx.Tx, error) {
	_, statementTimeout := s.summaryBuild.limits()
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: level, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('statement_timeout', $1, true)`, strconv.FormatInt(statementTimeout.Milliseconds(), 10)); err != nil {
		tx.Rollback(ctx) //nolint:errcheck // read only
		return nil, err
	}
	return tx, nil
}

// builtSummary is what a build made and what the check before sending needs to look at again.
type builtSummary struct {
	data  *templates.SummaryData
	email string
	// recipient is what the build was asked for; cards are the rules the card sections were read
	// by, changedSince where "changed" started, and notificationIDs the notifications of
	// data.Notifications.Entries, in the same order.
	recipient       summaryRecipient
	cards           summaryCards
	changedSince    time.Time
	notificationIDs []int64
}

// errSummaryChoicesChanged says that the person changed what their summary holds while it was
// built; the job gives the claim back so that the next run builds it as they chose.
var errSummaryChoicesChanged = errors.New("the summary choices changed while it was built")

// summaryRecipient is the user as the summary reads them: who gets it, and everything that decides
// what it holds. The check before sending reads it again and finds out whether the person
// changed their choices meanwhile.
type summaryRecipient struct {
	name, email, timeZone, frequency string
	soonDays                         int
	isAllBoards, isAssignedOnly      bool
	hasOverdue, hasDue, hasSoon      bool
	hasChanged, hasNotifications     bool
	// pickedBoards are the boards of "only these boards", in id order; none while all are on.
	pickedBoards []string
}

// hasSameChoices says whether another read of the recipient asks for the same content: all but the
// name, which is only a greeting.
func (r summaryRecipient) hasSameChoices(other summaryRecipient) bool {
	other.name = r.name
	return r.email == other.email && r.timeZone == other.timeZone && r.frequency == other.frequency && r.soonDays == other.soonDays &&
		r.isAllBoards == other.isAllBoards && r.isAssignedOnly == other.isAssignedOnly &&
		r.hasOverdue == other.hasOverdue && r.hasDue == other.hasDue && r.hasSoon == other.hasSoon &&
		r.hasChanged == other.hasChanged && r.hasNotifications == other.hasNotifications && slices.Equal(r.pickedBoards, other.pickedBoards)
}

// loadSummaryRecipient reads the user if they are still due a summary: the switch on, an active
// person, the address confirmed, a zone the database knows. It returns nil otherwise.
func loadSummaryRecipient(ctx context.Context, tx pgx.Tx, userID string) (*summaryRecipient, error) {
	var user summaryRecipient
	err := tx.QueryRow(ctx,
		`SELECT name, email, daily_summary_time_zone, daily_summary_frequency, daily_summary_soon_days,
		        daily_summary_all_boards, daily_summary_assigned_only, daily_summary_overdue, daily_summary_due,
		        daily_summary_soon, daily_summary_changed, daily_summary_notifications,
		        CASE WHEN daily_summary_all_boards THEN '{}'::text[]
		             ELSE coalesce((SELECT array_agg(board_id::text ORDER BY board_id) FROM daily_summary_boards WHERE user_id = users.id), '{}') END
		 FROM users
		 WHERE id = $1 AND daily_summary AND confirmed_email = email AND NOT deactivated AND NOT is_bot
		   AND daily_summary_time_zone IS NOT NULL AND daily_summary_zone_ok(daily_summary_time_zone)`, userID).
		Scan(&user.name, &user.email, &user.timeZone, &user.frequency, &user.soonDays, &user.isAllBoards, &user.isAssignedOnly,
			&user.hasOverdue, &user.hasDue, &user.hasSoon, &user.hasChanged, &user.hasNotifications, &user.pickedBoards)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &user, err
}

// summaryBounds are the instants that cut the sections, computed by the database in the user's
// zone: a day is a calendar day there, whatever its length in hours. "Due" runs from now to
// endOfDue (the end of today, or of the coming 7 days for a weekly summary), "due soon" from there
// to endOfSoon.
type summaryBounds struct {
	endOfDue, endOfSoon time.Time
}

// buildDailySummary reads what the summary of a claim says, and the address it goes to. It
// returns no data when there is nothing to say, or when the user no longer wants it (the switch,
// the address and the account are read again here): the claim stands then, the day is used.
func (s *Server) buildDailySummary(ctx context.Context, claim *dailySummaryClaim, m *mailer) (*builtSummary, error) {
	tx, err := s.beginSummaryRead(ctx, pgx.RepeatableRead)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // read only

	user, err := loadSummaryRecipient(ctx, tx, claim.userID)
	if err != nil || user == nil {
		return nil, err
	}
	isWeekly := user.frequency == "weekly"

	// Nothing is said when "only these boards" is on and none of them is left: not even the
	// notifications, which the person narrowed down to those boards.
	if !user.isAllBoards {
		var boardsLeft int
		err := tx.QueryRow(ctx,
			`SELECT count(*) FROM daily_summary_boards d JOIN boards b ON b.id = d.board_id
			 WHERE d.user_id = $1 AND `+isMemberOfBoard, claim.userID).Scan(&boardsLeft)
		if err != nil || boardsLeft == 0 {
			return nil, err
		}
	}

	bounds, err := summaryBoundsOf(ctx, tx, claim.at, user.timeZone, isWeekly, user.soonDays)
	if err != nil {
		return nil, err
	}
	location, err := time.LoadLocation(user.timeZone)
	if err != nil {
		log.Warn().Str("user", claim.userID).Msg("the time zone of a summary is unknown to Go, its dates are in UTC")
		location = time.UTC
	}
	data := &templates.SummaryData{
		Name: user.name, Now: claim.at, Location: location, IsWeekly: isWeekly,
		SoonDays: user.soonDays, AssignedOnly: user.isAssignedOnly,
		OpenURL: m.link("/"), CardsURL: m.link("/cards"), NotificationsURL: m.link("/settings/notifications"),
		SettingsURL: m.link("/settings/preferences"),
	}

	cards := summaryCards{tx: tx, m: m, userID: claim.userID, isAssignedOnly: user.isAssignedOnly}
	if !user.isAllBoards {
		cards.boardsSQL = ` AND b.id IN (SELECT board_id FROM daily_summary_boards WHERE user_id = $1)`
	}
	listed := []string{}
	if user.hasOverdue {
		if data.Overdue, listed, err = cards.dated(ctx, listed, `c.due_at < $2`, claim.at); err != nil {
			return nil, err
		}
	}
	if user.hasDue {
		if data.Due, listed, err = cards.dated(ctx, listed, `c.due_at >= $2 AND c.due_at < $3`, claim.at, bounds.endOfDue); err != nil {
			return nil, err
		}
	}
	if user.hasSoon {
		if data.Soon, listed, err = cards.dated(ctx, listed, `c.due_at >= $2 AND c.due_at < $3`, bounds.endOfDue, bounds.endOfSoon); err != nil {
			return nil, err
		}
	}
	if user.hasChanged {
		if data.Changed, err = cards.changed(ctx, listed, changedSince(claim, isWeekly)); err != nil {
			return nil, err
		}
	}
	var notificationIDs []int64
	if user.hasNotifications {
		if data.Notifications, notificationIDs, err = summaryNotifications(ctx, tx, claim.userID, !user.isAllBoards, m); err != nil {
			return nil, err
		}
	}
	if data.Overdue.Count+data.Due.Count+data.Soon.Count+data.Changed.Count+data.Notifications.Count == 0 {
		log.Debug().Str("user", claim.userID).Msg("nothing to say in a summary, none is sent")
		return nil, nil
	}
	return &builtSummary{data: data, email: user.email, recipient: *user, cards: cards, notificationIDs: notificationIDs, changedSince: changedSince(claim, isWeekly)}, nil
}

// summaryBoundsOf asks the database for the cut points of the sections. Every boundary adds days to
// the local timestamp before it is converted back, so that a 23 or 25 hour day is still one day.
func summaryBoundsOf(ctx context.Context, tx pgx.Tx, now time.Time, zone string, isWeekly bool, soonDays int) (summaryBounds, error) {
	dueDays := 1
	if isWeekly {
		dueDays = 7
	}
	var bounds summaryBounds
	err := tx.QueryRow(ctx,
		`WITH today AS (SELECT date_trunc('day', $1::timestamptz AT TIME ZONE $2) AS day)
		 SELECT ((day + make_interval(days => $3)) AT TIME ZONE $2), ((day + make_interval(days => $3 + $4)) AT TIME ZONE $2)
		 FROM today`, now, zone, dueDays, soonDays).
		Scan(&bounds.endOfDue, &bounds.endOfSoon)
	return bounds, err
}

// changedSince is where "changed" starts: the last summary, at most 7 days back; the first summary
// looks back a day, or a week for a weekly one. A claim that was released and made again has the
// same previous summary, so the answer is the same.
func changedSince(claim *dailySummaryClaim, isWeekly bool) time.Time {
	oldest := claim.at.Add(-dailySummaryChangedMaxAge)
	switch {
	case claim.prevAt != nil && claim.prevAt.After(oldest):
		return *claim.prevAt
	case claim.prevAt != nil || isWeekly:
		return oldest
	default:
		return claim.at.Add(-dailySummaryFirstChangedAge)
	}
}

// summaryCards reads the sections of cards of one summary.
type summaryCards struct {
	tx             pgx.Tx
	m              *mailer
	userID         string
	isAssignedOnly bool
	// boardsSQL narrows the boards to the picked ones; empty means all of the user's boards.
	boardsSQL string
}

// eligibleSQL is what makes a card one the user may be told about: open, on a board they are a
// member of (the conditions of GET /api/me/cards, pinned to it by a test), none that are done, and,
// by default, only the ones assigned to them. The cards c, lists l and boards b are joined; $1 is
// the user.
func (c summaryCards) eligibleSQL() string {
	sql := `NOT b.archived AND NOT l.archived AND NOT c.archived AND ` + isMemberOfBoard + c.boardsSQL + `
		  AND NOT ` + cardIsDone("c", "l")
	if c.isAssignedOnly {
		sql += ` AND EXISTS (SELECT 1 FROM card_members mine WHERE mine.card_id = c.id AND mine.user_id = $1)`
	}
	return sql
}

// query is the eligible cards that meet the conditions, in the order, one more than the cap of a
// section: the extra row only says that there are more. They are not counted, as counting reads
// every match.
func (c summaryCards) query(join, conditions, order string) string {
	return `SELECT c.id, c.title, ` + cardRefSQL("c") + `, c.due_at, b.id, b.title, l.title
		FROM cards c JOIN lists l ON l.id = c.list_id JOIN boards b ON b.id = c.board_id ` + join + `
		WHERE ` + c.eligibleSQL() + ` AND ` + conditions + `
		ORDER BY ` + order + ` LIMIT ` + strconv.Itoa(dailySummaryCardsPerSection+1)
}

// stillEligible is those of the cards that are still eligible, by the same rules the sections
// were read by.
func (c summaryCards) stillEligible(ctx context.Context, tx pgx.Tx, ids []string) (map[string]bool, error) {
	rows, err := tx.Query(ctx,
		`SELECT c.id FROM cards c JOIN lists l ON l.id = c.list_id JOIN boards b ON b.id = c.board_id
		 WHERE c.id = ANY($2::uuid[]) AND `+c.eligibleSQL(), c.userID, ids)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return setOf(found), err
}

// dated reads a section of cards by their due date, oldest first, from conditions on c.due_at
// with arguments numbered from $2, and adds the ids it lists to listed.
func (c summaryCards) dated(ctx context.Context, listed []string, conditions string, args ...any) (templates.SummaryCards, []string, error) {
	section, ids, err := c.read(ctx, c.query("", conditions, `c.due_at, c.id`), append([]any{c.userID}, args...)...)
	return section, append(listed, ids...), err
}

// changed reads the cards that changed since the time, newest first, leaving out those that an
// earlier section lists, the changes of the user themselves and the reminders.
//
// A change counts only if the user may see it: comments always, an event addressed to them (they
// have a notification for it, and the kind is not one the board's setting hides) and anything
// else only while the board's activity setting shows them its changes. The setting is not
// limited to changeKindsSQL, which is what notifications of watchers need: member additions of
// others and runs of a list's automation are recorded changes too. The user is a member of the
// board, so what canReadSQL checks reduces to this. The setting is evaluated once per card, not
// per activity row, which is what makes a card with a long history cheap, and it is the one of the
// card's current board: the older activity of a moved card follows the new board's setting (no
// activity text is shown, only that the card changed).
func (c summaryCards) changed(ctx context.Context, listed []string, since time.Time) (templates.SummaryCards, error) {
	section, _, err := c.read(ctx, c.query(changedJoinSQL, `NOT c.id = ANY($3::uuid[])`, `changes.at DESC, c.id`), c.userID, since, listed)
	return section, err
}

// stillChanged is those of the cards that are still eligible and still have a change since the
// time that the user may see: the setting of the board may have hidden it since it was read.
func (c summaryCards) stillChanged(ctx context.Context, tx pgx.Tx, ids []string, since time.Time) (map[string]bool, error) {
	rows, err := tx.Query(ctx,
		`SELECT c.id FROM cards c JOIN lists l ON l.id = c.list_id JOIN boards b ON b.id = c.board_id `+changedJoinSQL+`
		 WHERE c.id = ANY($3::uuid[]) AND `+c.eligibleSQL(), c.userID, since, ids)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return setOf(found), err
}

func setOf(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// changedJoinSQL joins the cards (c, b) to the newest change since $2 that $1 may see, which
// the card needs to have.
var changedJoinSQL = `JOIN LATERAL (SELECT ` + activityShownSQL("b.id", "$1::uuid") + ` AS is_shown) setting ON true
	         JOIN LATERAL (SELECT max(a.created_at) AS at FROM activity a
	           WHERE a.card_id = c.id AND a.created_at > $2 AND a.user_id IS DISTINCT FROM $1::uuid
	             AND a.kind <> ` + activityCardDueSoon.sql() + ` AND (a.kind = ` + activityCommentAdded.sql() + ` OR setting.is_shown
	               OR (a.kind NOT IN (` + changeKindsSQL + `) AND EXISTS (SELECT 1 FROM notifications n WHERE n.activity_id = a.id AND n.user_id = $1::uuid)))) changes
	         ON changes.at IS NOT NULL`

// read runs a query of cards, whose rows come in the order to show, and groups the cards by board
// in the order the boards first appear. A row beyond the cap only tells there are more.
func (c summaryCards) read(ctx context.Context, query string, args ...any) (templates.SummaryCards, []string, error) {
	rows, err := c.tx.Query(ctx, query, args...)
	if err != nil {
		return templates.SummaryCards{}, nil, err
	}
	defer rows.Close()
	var section templates.SummaryCards
	var ids []string
	boardIndex := map[string]int{}
	for rows.Next() {
		var card templates.SummaryCard
		var cardID, boardID, boardName string
		if err := rows.Scan(&cardID, &card.Title, &card.Ref, &card.Due, &boardID, &boardName, &card.List); err != nil {
			return section, nil, err
		}
		if len(ids) == dailySummaryCardsPerSection {
			section.IsCut = true
			continue
		}
		card.ID = cardID
		card.URL = c.m.link("/b/" + boardID + "/c/" + cardID)
		i, isKnown := boardIndex[boardID]
		if !isKnown {
			i = len(section.Boards)
			boardIndex[boardID] = i
			section.Boards = append(section.Boards, templates.SummaryBoard{Name: boardName, URL: c.m.link("/b/" + boardID)})
		}
		section.Boards[i].Cards = append(section.Boards[i].Cards, card)
		ids = append(ids, cardID)
		section.Count++
	}
	return section, ids, rows.Err()
}

// summaryNotifications counts the unread notifications the user can read and loads the newest.
// Chat messages are left out (a mention in a chat stays), the switches of the mail copies and
// mailed_at are ignored, and nothing is marked read. With isNarrowed, only those of the picked
// boards count, and rows without a board (a team's) are left out.
func summaryNotifications(ctx context.Context, tx pgx.Tx, userID string, isNarrowed bool, m *mailer) (templates.SummaryNotifications, []int64, error) {
	result := templates.SummaryNotifications{MaxCount: dailySummaryNotificationCount}
	err := tx.QueryRow(ctx,
		`SELECT count(*) FROM (SELECT 1 FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 AND `+unreadReadableSQL(isNarrowed)+` LIMIT `+strconv.Itoa(dailySummaryNotificationCount)+`) counted`, userID).Scan(&result.Count)
	if err != nil || result.Count == 0 {
		return result, nil, err
	}
	found, err := loadNotifications(ctx, tx, userID, unreadSummarySQL(isNarrowed)+` ORDER BY n.id DESC LIMIT `+strconv.Itoa(dailySummaryNotifications))
	if err != nil {
		return result, nil, err
	}
	ids := make([]int64, len(found))
	for i, n := range found {
		ids[i] = n.ID
		path := pathOfNotification(n)
		if path == "" {
			path = "/" // a chat has no page of its own
		}
		result.Entries = append(result.Entries, templates.SummaryNotification{Text: summaryLineOfNotification(n), URL: m.link(path)})
	}
	return result, ids, err
}

// unreadReadableSQL is what makes a notification one the summary counts: unread, no chat message,
// and one the user can read. n and a are joined, and $1 is the user. With isNarrowed only those of
// the picked boards count, and rows without a board (a team's) are left out.
func unreadReadableSQL(isNarrowed bool) string {
	return unreadSummarySQL(isNarrowed) + ` AND ` + canReadSQL("n.user_id")
}

// unreadSummarySQL is unreadReadableSQL without canReadSQL, which loadNotifications adds. A
// notification about a card that is on a board the user cannot read now is left out, not blanked:
// a standing mail has no use for a line that says nothing.
func unreadSummarySQL(isNarrowed bool) string {
	sql := `n.read_at IS NULL AND (` + notificationReasonSQL + `) <> ` + reasonChat.sql() + `
	  AND (a.card_id IS NULL OR NOT EXISTS (SELECT 1 FROM cards c WHERE c.id = a.card_id AND NOT ` + cardReadableSQL("c", "n.user_id") + `))`
	if isNarrowed {
		sql += ` AND a.board_id IN (SELECT board_id FROM daily_summary_boards WHERE user_id = $1)`
	}
	return sql
}

// dailySummaryMail builds the mail of a claim, or returns nil when there is nothing to send. The
// build reads one snapshot, which can take a while, so right before the mail is handed over
// (the caller sends it at once) what the snapshot said is checked again: the account, the switch
// and the address, and the access to every card and notification the mail names. What was lost
// is dropped, and the mail with it when nothing is left. What remains is the short window between
// that check and the handoff. A build that exceeds its limits gives errSummaryTooSlow.
func (s *Server) dailySummaryMail(ctx context.Context, m *mailer, linkKey []byte, claim *dailySummaryClaim) (*mail.Message, error) {
	timeout, _ := s.summaryBuild.limits()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	built, err := s.buildDailySummary(ctx, claim, m)
	if err != nil || built == nil {
		return nil, slowOrError(err)
	}
	if hook := s.summaryBuild.afterBuild; hook != nil {
		hook()
	}
	isStillSendable, err := s.confirmSummary(ctx, claim.userID, built)
	if err != nil || !isStillSendable {
		return nil, slowOrError(err)
	}
	token, err := newUnsubscribeToken(summaryUnsubscribe, linkKey, claim.userID, built.email)
	if err != nil {
		return nil, err
	}
	built.data.UnsubscribeURL = m.link(summaryUnsubscribe.pageURL(token))
	msg, err := templates.DailySummary(m.site(), *built.data)
	if err != nil {
		return nil, err
	}
	msg.To = built.email
	msg.Headers = unsubscribeHeaders(m.link(summaryUnsubscribe.apiPath + "?token=" + url.QueryEscape(token)))
	return &msg, nil
}

// confirmSummary is the check right before sending, in a transaction of its own that sees what
// was committed since the build. The user must still be active and want the summary at the address
// the mail goes to (else it is dropped), and still ask for the same content (else the build is
// stale, errSummaryChoicesChanged). Every card and notification of the mail must still be one they
// may be told about by the rules of the build, the "changed" cards also still by a change they
// may see; what is not is taken out of built.data, and the unread count is counted again with the
// permissions of now. It says whether anything is left to send.
func (s *Server) confirmSummary(ctx context.Context, userID string, built *builtSummary) (bool, error) {
	tx, err := s.beginSummaryRead(ctx, pgx.ReadCommitted)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // read only

	now, err := loadSummaryRecipient(ctx, tx, userID)
	if err != nil || now == nil || now.email != built.email {
		return false, err
	}
	if !built.recipient.hasSameChoices(*now) {
		return false, errSummaryChoicesChanged
	}

	data := built.data
	for _, section := range []*templates.SummaryCards{&data.Overdue, &data.Due, &data.Soon} {
		if err := keepEligible(ctx, section, func(ids []string) (map[string]bool, error) { return built.cards.stillEligible(ctx, tx, ids) }); err != nil {
			return false, err
		}
	}
	err = keepEligible(ctx, &data.Changed, func(ids []string) (map[string]bool, error) {
		return built.cards.stillChanged(ctx, tx, ids, built.changedSince)
	})
	if err != nil {
		return false, err
	}
	if err := keepReadableNotifications(ctx, tx, userID, built); err != nil {
		return false, err
	}
	return data.Overdue.Count+data.Due.Count+data.Soon.Count+data.Changed.Count+data.Notifications.Count > 0, nil
}

// keepEligible takes the cards that the lookup does not name out of a section.
func keepEligible(ctx context.Context, section *templates.SummaryCards, lookup func(ids []string) (map[string]bool, error)) error {
	var ids []string
	for _, board := range section.Boards {
		for _, card := range board.Cards {
			ids = append(ids, card.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	eligible, err := lookup(ids)
	if err != nil {
		return err
	}
	section.KeepOnly(eligible)
	return nil
}

// keepReadableNotifications drops the entries the user can no longer read and counts the unread
// notifications again with the permissions of now, up to the same cap as the build: the count
// reaches beyond the entries, so what was lost cannot be taken off it one by one.
func keepReadableNotifications(ctx context.Context, tx pgx.Tx, userID string, built *builtSummary) error {
	notifications := &built.data.Notifications
	if notifications.Count == 0 {
		return nil
	}
	isNarrowed := !built.recipient.isAllBoards
	err := tx.QueryRow(ctx,
		`SELECT count(*) FROM (SELECT 1 FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 AND `+unreadReadableSQL(isNarrowed)+` LIMIT `+strconv.Itoa(dailySummaryNotificationCount)+`) counted`, userID).Scan(&notifications.Count)
	if err != nil || notifications.Count == 0 {
		notifications.Entries = nil
		return err
	}
	rows, err := tx.Query(ctx,
		`SELECT n.id FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 AND n.id = ANY($2) AND `+unreadReadableSQL(isNarrowed), userID, built.notificationIDs)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	readable := make(map[int64]bool, len(found))
	for _, id := range found {
		readable[id] = true
	}
	var kept []templates.SummaryNotification
	for i, id := range built.notificationIDs {
		if readable[id] {
			kept = append(kept, notifications.Entries[i])
		}
	}
	notifications.Entries = kept
	return nil
}
