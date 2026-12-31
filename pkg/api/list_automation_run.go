package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// Running the automation of a list: see "List automation" in docs/design.md, which also says why
// every check here is made again at run time.

// automationUsersSQL selects the people the rules of a list involve: whose rights they run with
// (on a personal board only: a team's rules run with nobody's) and whom they add to cards. A
// transaction that may run the rule locks them, see automationPlan.
const automationUsersSQL = `SELECT a.updated_by::text FROM list_automations a JOIN lists l ON l.id = a.list_id
	JOIN boards b ON b.id = l.board_id WHERE a.list_id = $1 AND b.owner_team_id IS NULL
	UNION SELECT x.user_id::text FROM list_automation_actions x JOIN list_automations a ON a.id = x.rule_id
	WHERE a.list_id = $1 AND x.user_id IS NOT NULL`

// Why a step was skipped, as the run entry records it.
const (
	skippedCardArchived  = "the card is archived"
	skippedListArchived  = "the list is archived"
	skippedListGone      = "the list does not exist"
	skippedNoDueDate     = "the card has no due date"
	skippedNotMember     = "not a member of this board"
	skippedTooManyCopies = "too many cards created from copies"
)

// arrival is a card that was added to a list by the request of a user.
type arrival struct {
	boardID, listID, cardID string
	// triggeredBy is the user whose request added the card.
	triggeredBy string
	// copiesAllowed is the number of copies the user's hourly allowance paid for, see
	// takeCopyAllowance.
	copiesAllowed int
}

// automationStep is an action as the run entry records it: with the copy it made and why it was
// skipped, if it was.
type automationStep struct {
	automationAction
	CardID  string `json:"card_id,omitempty"`
	Skipped string `json:"skipped,omitempty"`
}

// automationRun says what a run did to the card.
type automationRun struct {
	Ran bool
	// ListID is the list the card is in after the run.
	ListID string
}

// automationPlan returns the plan function of inTxReplanned for a transaction that may run the
// automation of the list (the people of the rule are only known by reading it), and the check
// the transaction's callback starts with: under the locks, the rule still involves the same
// people, else errPlanStale plans again. That also notices a transfer of the board between a
// person and a team, which changes whether the rules' last savers are involved at all.
func (s *Server) automationPlan(ctx context.Context, boardID, listID string) (plan func() (txPlan, error), requireSamePeople func(tx pgx.Tx) error) {
	var plannedUsers []string
	plan = func() (txPlan, error) {
		var err error
		if plannedUsers, err = queryIDs(ctx, s.db, automationUsersSQL, listID); err != nil {
			return txPlan{}, err
		}
		// The setter must stay active while the rule runs, and the people it adds must stay as
		// they are while they are added, like the target of addCardMember.
		users := rowLocks{}
		for _, userID := range plannedUsers {
			users[userID] = lockShare
		}
		return txPlan{Users: users, Boards: []string{boardID}}, nil
	}
	requireSamePeople = func(tx pgx.Tx) error {
		return requireSameIDs(ctx, tx, plannedUsers, automationUsersSQL, listID)
	}
	return plan, requireSamePeople
}

// takeCopyAllowance charges the user's hourly allowance of cards made from copies for the
// copies a card that arrives in the list is likely to make, and says how many copies the arrival
// may make: the copy actions of all the list's rules, or none when the allowance is used up. It
// is taken once, before the transaction: the transaction's plan and callback can run again. A
// charge for a card that then does not arrive (it moved or was archived meanwhile, the owner of
// a rule lost their rights) is not given back; it is only against the user's own allowance. The
// copies of rules that are paused are counted too, which charges conservatively: whether a rule
// runs is only known under the lock.
func (s *Server) takeCopyAllowance(ctx context.Context, userID, listID string) (copiesAllowed int, err error) {
	var copies int
	err = s.db.QueryRow(ctx,
		`SELECT count(*) FROM list_automation_actions x JOIN list_automations a ON a.id = x.rule_id
		 WHERE a.list_id = $1 AND x.kind = $2`, listID, automationCopy).Scan(&copies)
	if err != nil || copies == 0 || !s.cardCopyStarts.allow(userID, copies) {
		return 0, err
	}
	return copies, nil
}

// runListAutomation runs the rules of the list the card arrived in, in their order, as part of
// the transaction of the change that brought it, so that all of it commits or none. On a personal
// board each rule runs with the rights of the person who saved it: a rule whose owner is
// deactivated or no editor any more is skipped, and the other rules and the request go on. On a
// team board the rules run as the team and check nothing about a person: only a rule that needs
// review is skipped. A card that is archived or a template does not trigger a rule. A rule that
// moves or archives the card ends the run: the rules after it do not run.
// Actions that cannot run (a list was archived, a member left, a budget is full) are skipped one
// by one and recorded as such. The actions never call the handlers of the arrival, so nothing
// they do triggers a rule.
//
// The caller holds the board and the people of the rules locked (automationPlan).
func (s *Server) runListAutomation(ctx context.Context, tx pgx.Tx, in arrival) (automationRun, error) {
	rows, err := tx.Query(ctx,
		`SELECT a.id, a.created_by, c.name, a.updated_by, u.name, b.owner_team_id IS NOT NULL, `+automationPausedSQL("a", "b", "u", "$3")+`
		 FROM list_automations a JOIN boards b ON b.id = $2 JOIN users u ON u.id = a.updated_by JOIN users c ON c.id = a.created_by
		 WHERE a.list_id = $1 ORDER BY a.position`,
		in.listID, in.boardID, int(roleEditor))
	if err != nil {
		return automationRun{}, err
	}
	type ruleToRun struct {
		id       string
		actor    automationActor
		isPaused bool
	}
	rules, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (rule ruleToRun, err error) {
		var createdBy, updatedBy automationAuthor
		var isTeam bool
		err = row.Scan(&rule.id, &createdBy.ID, &createdBy.Name, &updatedBy.ID, &updatedBy.Name, &isTeam, &rule.isPaused)
		rule.actor = newAutomationActor(isTeam, createdBy, updatedBy)
		return rule, err
	})
	if err != nil || len(rules) == 0 {
		return automationRun{}, err
	}
	var isWork bool
	if err := tx.QueryRow(ctx, `SELECT NOT archived AND NOT is_template FROM cards WHERE id = $1`, in.cardID).Scan(&isWork); err != nil {
		return automationRun{}, err
	}
	if !isWork {
		return automationRun{}, nil
	}
	ruleIDs := make([]string, len(rules))
	for i, rule := range rules {
		ruleIDs[i] = rule.id
	}
	actionsOf, err := readAutomationActions(ctx, tx, ruleIDs)
	if err != nil {
		return automationRun{}, err
	}

	// One card for all rules: a rule sees what the ones before it did.
	card := automationCard{arrival: in, currentListID: in.listID}
	isRan := false
	for _, rule := range rules {
		actions := actionsOf[rule.id]
		if rule.isPaused || len(actions) == 0 {
			continue
		}
		card.actor = rule.actor
		steps := make([]automationStep, len(actions))
		for i, action := range actions {
			steps[i].automationAction = action
			if card.isArchived {
				steps[i].Skipped = skippedCardArchived
				continue
			}
			if err := s.runAutomationAction(ctx, tx, &card, &steps[i]); err != nil {
				return automationRun{}, err
			}
		}
		isRan = true
		err = recordActivity(ctx, tx, activityEntry{
			BoardID: &in.boardID, CardID: &in.cardID, ActorID: rule.actor.id, Kind: activityAutomationRan,
			Data:        rule.actor.stamp(map[string]any{"list_id": in.listID, "rule_id": rule.id, "steps": steps}, in.listID),
			ExceptUsers: card.exceptUsers(),
		})
		if err != nil {
			return automationRun{}, err
		}
		if card.isArchived || card.currentListID != in.listID {
			break
		}
	}
	if !isRan {
		return automationRun{}, nil
	}
	if err := card.announce(ctx, tx); err != nil {
		return automationRun{}, err
	}
	return automationRun{Ran: true, ListID: card.currentListID}, nil
}

// automationCard is the card a run works on as the earlier steps left it.
type automationCard struct {
	arrival
	// actor is who the rule that runs now acts as; each rule sets it.
	actor automationActor
	// currentListID is the list the card is in now; listID (the arrival's) is the list of the rules.
	currentListID string
	isArchived    bool
	copies        []copiedCard
}

type copiedCard struct{ cardID, listID string }

// runAutomationAction runs one step. A step that cannot run is marked skipped with the reason;
// only a failure of the database is an error, which ends the request.
func (s *Server) runAutomationAction(ctx context.Context, tx pgx.Tx, card *automationCard, step *automationStep) error {
	setCard := func(assignment string, args ...any) error {
		_, err := tx.Exec(ctx, `UPDATE cards SET `+assignment+`, updated_at = now() WHERE id = $1`, append([]any{card.cardID}, args...)...)
		return err
	}
	switch step.Kind {
	case automationMove, automationCopy:
		if step.Kind == automationCopy && len(card.copies) >= card.copiesAllowed {
			step.Skipped = skippedTooManyCopies
			return nil
		}
		var err error
		if step.Skipped, err = openListSkipReason(ctx, tx, card.boardID, *step.ListID); err != nil || step.Skipped != "" {
			return err
		}
		if step.Kind == automationCopy {
			return s.copyCardInAutomation(ctx, tx, card, step)
		}
		return moveCardInAutomation(ctx, tx, card, *step.ListID, *step.Placement)
	case automationAddLabel:
		return skipOnRefusal(step, s.addLabelToCard(ctx, tx, card.boardID, card.cardID, *step.LabelID))
	case automationRemoveLabel:
		_, err := tx.Exec(ctx, `DELETE FROM card_labels WHERE card_id = $1 AND label_id = $2`, card.cardID, *step.LabelID)
		return err
	case automationAddMember:
		role, err := boardRoleOf(ctx, tx, *step.UserID, card.boardID)
		if err != nil {
			return err
		}
		if role < roleViewer {
			step.Skipped = skippedNotMember
			return nil
		}
		_, err = s.addMemberToCard(ctx, tx, card.boardID, card.cardID, *step.UserID, card.actor.id,
			card.actor.stamp(map[string]any{"automation_list_id": card.listID}, card.listID), card.exceptUsers())
		return skipOnRefusal(step, err)
	case automationSetDue:
		// The time of the day of the run, to the minute, in UTC.
		dueAt := time.Now().UTC().AddDate(0, 0, *step.Days).Truncate(time.Minute)
		return setCard(`due_at = $2`, dueAt)
	case automationClearDue:
		return setCard(`due_at = NULL`)
	case automationCompleteDue:
		tag, err := tx.Exec(ctx, `UPDATE cards SET due_complete = true, updated_at = now() WHERE id = $1 AND due_at IS NOT NULL`, card.cardID)
		if err == nil && tag.RowsAffected() == 0 {
			step.Skipped = skippedNoDueDate
		}
		return err
	case automationArchive:
		card.isArchived = true
		return setCard(`archived = true`)
	case automationSetMarker:
		return setCard(`marker = $2`, *step.Marker)
	case automationClearMarker:
		return setCard(`marker = NULL`)
	}
	return nil
}

// openListSkipReason is the reason a move or copy cannot go to the list, empty when it can.
func openListSkipReason(ctx context.Context, tx pgx.Tx, boardID, listID string) (string, error) {
	var isArchived bool
	err := tx.QueryRow(ctx, `SELECT archived FROM lists WHERE id = $1 AND board_id = $2`, listID, boardID).Scan(&isArchived)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return skippedListGone, nil
	case err != nil:
		return "", err
	case isArchived:
		return skippedListArchived, nil
	}
	return "", nil
}

// exceptUsers are the people an entry of the run does not notify: for a team's automation, whose
// entries have no actor to leave out, the user whose request caused it. For a personal rule the
// actor is left out, as the person who made the change.
func (card *automationCard) exceptUsers() []string {
	if card.actor.isTeam {
		return []string{card.triggeredBy}
	}
	return nil
}

// moveCardInAutomation puts the card at the top or the end of the list. The move is a change of
// its own that notifies the watchers of the list, as a person's move does, by the person whose
// rights the rule runs with (nobody, for a team's rule).
func moveCardInAutomation(ctx context.Context, tx pgx.Tx, card *automationCard, toListID, placement string) error {
	index := math.MaxInt32
	if placement == placementTop {
		index = 0
	}
	if _, _, err := moveTo(ctx, tx, "cards", "list_id", toListID, card.cardID, index); err != nil {
		return err
	}
	err := recordActivity(ctx, tx, activityEntry{
		BoardID: &card.boardID, CardID: &card.cardID, ActorID: card.actor.id, Kind: activityCardMoved,
		Data:        card.actor.stamp(map[string]any{"from_list_id": card.currentListID, "to_list_id": toListID, "automation_list_id": card.listID}, card.listID),
		ExceptUsers: card.exceptUsers(),
	})
	card.currentListID = toListID
	return err
}

// copyCardInAutomation makes a copy of the card at the top or the end of the list, within the
// board's limit of open cards.
func (s *Server) copyCardInAutomation(ctx context.Context, tx pgx.Tx, card *automationCard, step *automationStep) error {
	if err := s.requireRoomForOpenCard(ctx, tx, card.boardID); err != nil {
		return skipOnRefusal(step, err)
	}
	copyID, copyTitle, err := copyCardTo(ctx, tx, card.boardID, *step.ListID, *step.Placement, card.cardID, "", card.actor.id)
	if err != nil {
		return err
	}
	if err := refreshCardLinks(ctx, tx, copyID); err != nil {
		return err
	}
	// The run itself is not in the board log, so the copy has to be: a card that was created.
	// Whoever set the rule up is an id here, named when the log is read.
	data := map[string]any{"list_id": *step.ListID, "title": copyTitle, "automation_list_id": card.listID}
	if card.actor.isTeam {
		data["set_up_by_id"], data["changed_by_id"] = card.actor.setUpBy.ID, card.actor.changedBy.ID
	}
	err = recordActivity(ctx, tx, activityEntry{
		BoardID: &card.boardID, CardID: &copyID, ActorID: card.actor.id, Kind: activityCardCreated, Data: data, NoWatchers: true,
	})
	if err != nil {
		return err
	}
	step.CardID = copyID
	card.copies = append(card.copies, copiedCard{cardID: copyID, listID: *step.ListID})
	return nil
}

// skipOnRefusal turns the refusal of a limit (a 400, or a 404 for something that went away) into
// a skipped step. The helpers that refuse only read, so the transaction goes on. Any other error
// is not about the rule and ends the request.
func skipOnRefusal(step *automationStep, err error) error {
	var refusal *apiError
	if errors.As(err, &refusal) && (refusal.status == http.StatusBadRequest || refusal.status == http.StatusNotFound) {
		step.Skipped = refusal.message
		return nil
	}
	return err
}

// announce tells the viewers of the board what the run did. The events carry no client id, so the
// tab of the person who moved the card refetches too: it would otherwise keep the card where the
// person dropped it, not where the rule sent it.
func (card *automationCard) announce(ctx context.Context, tx pgx.Tx) error {
	events := []event{{BoardID: card.boardID, Type: eventCardUpdated, CardID: card.cardID}}
	if card.currentListID != card.listID {
		events = append(events, event{BoardID: card.boardID, Type: eventCardMoved, CardID: card.cardID, ListID: card.currentListID})
	}
	for _, copied := range card.copies {
		events = append(events, event{BoardID: card.boardID, Type: eventCardCreated, CardID: copied.cardID, ListID: copied.listID})
	}
	for _, e := range events {
		if err := emitBoardEvent(ctx, tx, "", e); err != nil {
			return err
		}
	}
	return nil
}
