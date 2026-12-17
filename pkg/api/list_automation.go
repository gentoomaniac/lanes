package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/emoji"
)

// List automation: when a card is added to a list, the list's actions run with the rights of the
// person who saved the rule last. This file stores and shows the rule; see "List automation" in
// docs/design.md.

// The kinds of action, as stored and sent to clients.
const (
	automationMove        = "move"
	automationCopy        = "copy"
	automationAddLabel    = "add_label"
	automationRemoveLabel = "remove_label"
	automationAddMember   = "add_member"
	automationSetDue      = "set_due"
	automationClearDue    = "clear_due"
	automationCompleteDue = "complete_due"
	automationArchive     = "archive"
	automationSetMarker   = "set_marker"
	automationClearMarker = "clear_marker"

	// maxAutomationDays is how far ahead "N days from now" may reach.
	maxAutomationDays = 365

	// The setting automation_actions_per_rule: its default and its largest value.
	defaultAutomationActionsPerRule = 10
	maxAutomationActionsPerRule     = 50
)

// Where a move or copy puts the card in the target list.
const (
	placementTop    = "top"
	placementBottom = "bottom"
)

// automationParameter is the one field each kind takes; the others must be absent.
var automationParameter = map[string]string{
	automationMove:        "list_id",
	automationCopy:        "list_id",
	automationAddLabel:    "label_id",
	automationRemoveLabel: "label_id",
	automationAddMember:   "user_id",
	automationSetDue:      "days",
	automationClearDue:    "",
	automationCompleteDue: "",
	automationArchive:     "",
	automationSetMarker:   "marker",
	automationClearMarker: "",
}

// automationAction is one step of a rule.
type automationAction struct {
	Kind    string  `json:"kind" enum:"move,copy,add_label,remove_label,add_member,set_due,clear_due,complete_due,archive,set_marker,clear_marker"`
	ListID  *string `json:"list_id,omitempty" doc:"The target list of move and copy: an open list of the same board, not this one."`
	LabelID *string `json:"label_id,omitempty" doc:"The label of add_label and remove_label: a label of the board."`
	UserID  *string `json:"user_id,omitempty" doc:"The person add_member adds: a member of the board."`
	Days    *int    `json:"days,omitempty" doc:"set_due: the due date is this many days (0 to 365) from the moment the rule runs."`
	Marker  *string `json:"marker,omitempty" doc:"set_marker: one emoji."`
	// Placement is not the one parameter of its kind: move and copy may carry it besides list_id.
	Placement *string `json:"placement,omitempty" enum:"top,bottom" doc:"move and copy: where the card goes in the target list. Left out when saving it means bottom; always given when reading."`
}

// automationSetter is the person whose rights the rule runs with.
type automationSetter struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
	Bot         bool    `json:"bot"`
}

type listAutomation struct {
	SetBy  automationSetter `json:"set_by"`
	Paused bool             `json:"paused" doc:"The rule does not run: its owner is deactivated or can no longer edit the board. Saving it again makes the caller its owner."`
	// PausedReason is only given to editors; everybody else sees the paused flag.
	PausedReason string             `json:"paused_reason,omitempty" enum:"inactive,not_editor"`
	Actions      []automationAction `json:"actions"`
}

type putListAutomationRequest struct {
	Actions []automationAction `json:"actions" doc:"The rule's actions in the order they run: at least one, at most the server setting automation_actions_per_rule (10 by default), at most one move and 3 copies."`
}

func (s *Server) registerListAutomationRoutes() {
	s.routeAuthed("GET /api/lists/{id}/automation", s.getListAutomation)
	s.routeAuthed("PUT /api/lists/{id}/automation", peopleOnly(s.putListAutomation))
	s.routeAuthed("DELETE /api/lists/{id}/automation", s.deleteListAutomation)
}

// attachListAutomations sets the automation flags of the lists, which all belong to one board.
// A rule without actions (its last action's list or label was deleted) is no rule.
func attachListAutomations(ctx context.Context, db querier, lists []list) error {
	listIDs := make([]string, len(lists))
	for i, l := range lists {
		listIDs[i] = l.ID
	}
	rows, err := db.Query(ctx,
		`SELECT a.list_id, u.deactivated OR board_access_level(l.board_id, a.set_by) < $2
		 FROM list_automations a JOIN lists l ON l.id = a.list_id JOIN users u ON u.id = a.set_by
		 WHERE a.list_id = ANY($1::uuid[]) AND EXISTS (SELECT 1 FROM list_automation_actions x WHERE x.list_id = a.list_id)`,
		listIDs, int(roleEditor))
	if err != nil {
		return err
	}
	defer rows.Close()
	isPaused := map[string]bool{}
	for rows.Next() {
		var listID string
		var paused bool
		if err := rows.Scan(&listID, &paused); err != nil {
			return err
		}
		isPaused[listID] = paused
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range lists {
		paused, hasAutomation := isPaused[lists[i].ID]
		lists[i].HasAutomation = hasAutomation
		lists[i].AutomationPaused = paused
	}
	return nil
}

// readListAutomation returns the list's rule, 404 when it has none.
func readListAutomation(ctx context.Context, db querier, boardID, listID string) (listAutomation, error) {
	var rule listAutomation
	var isDeactivated bool
	err := db.QueryRow(ctx,
		`SELECT u.id, u.name, u.avatar_color, `+avatarURLColumn("u.")+`, u.is_bot, u.deactivated
		 FROM list_automations a JOIN users u ON u.id = a.set_by WHERE a.list_id = $1`, listID).
		Scan(&rule.SetBy.ID, &rule.SetBy.Name, &rule.SetBy.AvatarColor, &rule.SetBy.AvatarURL, &rule.SetBy.Bot, &isDeactivated)
	if err != nil {
		return listAutomation{}, err
	}
	rows, err := db.Query(ctx,
		`SELECT kind, target_list_id, label_id, user_id, days, marker, placement
		 FROM list_automation_actions WHERE list_id = $1 ORDER BY position`, listID)
	if err != nil {
		return listAutomation{}, err
	}
	if rule.Actions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[automationAction]); err != nil {
		return listAutomation{}, err
	}
	if len(rule.Actions) == 0 {
		return listAutomation{}, errNotFound
	}
	setterRole, err := boardRoleOf(ctx, db, rule.SetBy.ID, boardID)
	if err != nil {
		return listAutomation{}, err
	}
	switch {
	case isDeactivated:
		rule.Paused, rule.PausedReason = true, "inactive"
	case setterRole < roleEditor:
		rule.Paused, rule.PausedReason = true, "not_editor"
	}
	return rule, nil
}

// withoutPausedReason keeps what only editors may know out of the rule.
func (rule listAutomation) withoutPausedReason() listAutomation {
	rule.PausedReason = ""
	return rule
}

func (s *Server) getListAutomation(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	// The rule names people, so readers of a public board do not get it.
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleViewer)
	if err != nil {
		return err
	}
	rule, err := readListAutomation(r.Context(), s.db, boardID, listID)
	if err != nil {
		return err
	}
	role, err := boardRoleOf(r.Context(), s.db, me.ID, boardID)
	if err != nil {
		return err
	}
	if role < roleEditor {
		rule = rule.withoutPausedReason()
	}
	writeJSON(w, http.StatusOK, rule)
	return nil
}

func (s *Server) putListAutomation(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var body putListAutomationRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	actionsPerRule, err := readSetting[int](r.Context(), s, s.db, settingAutomationActionsPerRule)
	if err != nil {
		return err
	}
	actions, err := s.checkedAutomationActions(body.Actions, actionsPerRule)
	if err != nil {
		return err
	}
	// The added people are locked like the target of addCardMember: the insert and the retired
	// bot check need the row stable.
	users := rowLocks{}
	for _, action := range actions {
		if action.UserID != nil {
			users.raise(*action.UserID, lockShare)
		}
	}
	var saved listAutomation
	err = s.inTxPlanned(r.Context(), txPlan{Users: users, Boards: []string{boardID}}, func(tx pgx.Tx) error {
		var isListThere bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM lists WHERE id = $1)`, listID).Scan(&isListThere); err != nil {
			return err
		}
		if !isListThere {
			return errNotFound
		}
		for i, action := range actions {
			if err := requireAutomationTarget(r.Context(), tx, boardID, listID, i, action); err != nil {
				return err
			}
		}
		_, err := tx.Exec(r.Context(),
			`INSERT INTO list_automations (list_id, set_by) VALUES ($1, $2)
			 ON CONFLICT (list_id) DO UPDATE SET set_by = excluded.set_by, updated_at = now()`, listID, me.ID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM list_automation_actions WHERE list_id = $1`, listID); err != nil {
			return err
		}
		for position, action := range actions {
			_, err := tx.Exec(r.Context(),
				`INSERT INTO list_automation_actions (list_id, position, kind, target_list_id, label_id, user_id, days, marker, placement)
				 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
				listID, position, action.Kind, action.ListID, action.LabelID, action.UserID, action.Days, action.Marker, action.Placement)
			if err != nil {
				return err
			}
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventListUpdated, ListID: listID}); err != nil {
			return err
		}
		saved, err = readListAutomation(r.Context(), tx, boardID, listID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

func (s *Server) deleteListAutomation(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM list_automations WHERE list_id = $1`, listID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventListUpdated, ListID: listID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// checkedAutomationActions validates what needs no database: the number of actions (at most
// actionsPerRule, a server setting that only counts when a rule is saved), the field each kind
// takes and its value; a move or copy without placement goes to the bottom. Ids are returned in
// the database's spelling, markers in their canonical form. What the board decides (does the
// label belong to it, is the person a member) is checked under its lock, in
// requireAutomationTarget.
func (s *Server) checkedAutomationActions(actions []automationAction, actionsPerRule int) ([]automationAction, error) {
	if len(actions) == 0 {
		return nil, badRequest("actions must not be empty; delete the automation to remove it")
	}
	if len(actions) > actionsPerRule {
		return nil, badRequest(fmt.Sprintf("at most %d actions are allowed here", actionsPerRule))
	}
	checked := slices.Clone(actions)
	var moves, copies int
	for i := range checked {
		action := &checked[i]
		parameter, isKnownKind := automationParameter[action.Kind]
		if !isKnownKind {
			return nil, badRequest(fmt.Sprintf("action %d: unknown kind %q", i+1, action.Kind))
		}
		if !action.hasOnly(parameter) {
			return nil, badRequest(fmt.Sprintf("action %d: %s takes %s", i+1, action.Kind, describeParameter(parameter)))
		}
		switch action.Kind {
		case automationMove:
			moves++
		case automationCopy:
			copies++
		}
		isPlaced := action.Kind == automationMove || action.Kind == automationCopy
		switch {
		case !isPlaced && action.Placement != nil:
			return nil, badRequest(fmt.Sprintf("action %d: only move and copy take placement", i+1))
		case isPlaced && action.Placement == nil:
			bottom := placementBottom
			action.Placement = &bottom
		case isPlaced && *action.Placement != placementTop && *action.Placement != placementBottom:
			return nil, badRequest(fmt.Sprintf("action %d: placement must be %s or %s", i+1, placementTop, placementBottom))
		}
		for _, idField := range []**string{&action.ListID, &action.LabelID, &action.UserID} {
			if *idField == nil {
				continue
			}
			parsed, err := parseID(**idField)
			if err != nil {
				return nil, badRequest(fmt.Sprintf("action %d: %s is not an id", i+1, parameter))
			}
			*idField = &parsed
		}
		if action.Days != nil && (*action.Days < 0 || *action.Days > maxAutomationDays) {
			return nil, badRequest(fmt.Sprintf("action %d: days must be between 0 and %d", i+1, maxAutomationDays))
		}
		if action.Marker != nil {
			marker, ok := emoji.Canonical(*action.Marker)
			if !ok {
				return nil, badRequest(fmt.Sprintf("action %d: marker must be exactly one emoji", i+1))
			}
			action.Marker = &marker
		}
	}
	if moves > 1 {
		return nil, badRequest("an automation moves the card at most once")
	}
	if copies > s.budgets.AutomationCopiesPerList {
		return nil, badRequest(fmt.Sprintf("at most %d copies are allowed here", s.budgets.AutomationCopiesPerList))
	}
	return checked, nil
}

// hasOnly says whether the action has the parameter field and no other; no parameter: none.
func (a automationAction) hasOnly(parameter string) bool {
	var given []string
	for _, field := range []struct {
		name  string
		isSet bool
	}{{"list_id", a.ListID != nil}, {"label_id", a.LabelID != nil}, {"user_id", a.UserID != nil}, {"days", a.Days != nil}, {"marker", a.Marker != nil}} {
		if field.isSet {
			given = append(given, field.name)
		}
	}
	if parameter == "" {
		return len(given) == 0
	}
	return slices.Equal(given, []string{parameter})
}

func describeParameter(parameter string) string {
	if parameter == "" {
		return "no parameter"
	}
	return "only " + parameter
}

// requireAutomationTarget checks, under the board lock, what the action names: a list of this
// board that is open and not the rule's own list, a label of the board, a member of the board
// who is not a retired bot. The same facts are checked again when the rule runs.
func requireAutomationTarget(ctx context.Context, tx pgx.Tx, boardID, listID string, index int, action automationAction) error {
	invalid := func(message string) error { return badRequest(fmt.Sprintf("action %d: %s", index+1, message)) }
	switch action.Kind {
	case automationMove, automationCopy:
		if *action.ListID == listID {
			return invalid("list_id must be another list")
		}
		var isArchived bool
		err := tx.QueryRow(ctx, `SELECT archived FROM lists WHERE id = $1 AND board_id = $2`, *action.ListID, boardID).Scan(&isArchived)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalid("list_id must be a list of this board")
		}
		if err != nil {
			return err
		}
		if isArchived {
			return invalid("list_id is an archived list")
		}
	case automationAddLabel, automationRemoveLabel:
		var isOnBoard bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM labels WHERE id = $1 AND board_id = $2)`, *action.LabelID, boardID).Scan(&isOnBoard)
		if err != nil {
			return err
		}
		if !isOnBoard {
			return invalid("label_id must be a label of this board")
		}
	case automationAddMember:
		role, err := boardRoleOf(ctx, tx, *action.UserID, boardID)
		if err != nil {
			return err
		}
		if role < roleViewer {
			return invalid("user_id must be a member of this board")
		}
		if err := refuseRetiredBot(ctx, tx, *action.UserID); err != nil {
			return err
		}
	}
	return nil
}
