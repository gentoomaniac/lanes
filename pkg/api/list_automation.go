package api

import (
	"context"
	"errors"
	"fmt"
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
	// The same for automation_rules_per_list.
	defaultAutomationRulesPerList = 1
	maxAutomationRulesPerList     = 10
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

// automationPerson is the person who saved a rule or a clean-up.
type automationPerson struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
	Bot         bool    `json:"bot"`
}

// automationRule is one rule of a list: its actions and who saved it.
type automationRule struct {
	ID        string           `json:"id"`
	CreatedBy automationPerson `json:"created_by" doc:"The person who saved the rule first."`
	UpdatedBy automationPerson `json:"updated_by" doc:"The person who saved the rule last, whose rights it runs with."`
	SetBy     automationPerson `json:"set_by" doc:"Deprecated: the same as updated_by, and removed in a later release."`
	Paused    bool             `json:"paused" doc:"The rule does not run. On a personal board: its last saver is deactivated or can no longer edit the board, and saving it again makes the caller its owner. On a team board a rule is never paused for a person, only while it needs review (paused_reason needs_review)."`
	// PausedReason is only given to editors; everybody else sees the paused flag.
	PausedReason string             `json:"paused_reason,omitempty" enum:"inactive,not_editor,needs_review" doc:"inactive: the last saver is deactivated. not_editor: they can no longer edit the board. needs_review: the rule was paused when the board became the team's; saving it starts it again."`
	Actions      []automationAction `json:"actions"`
}

// automationLimits are what the dialog needs to know to offer only what can be saved.
type automationLimits struct {
	Rules          int `json:"rules" doc:"The most rules a list may have (the server setting automation_rules_per_list)."`
	ActionsPerRule int `json:"actions_per_rule" doc:"The most actions a rule may have when it is saved (the server setting automation_actions_per_rule)."`
	Copies         int `json:"copies" doc:"The most copy actions the rules of a list may have together."`
}

// listAutomations are the rules of a list in the order they run, without the rules that have no
// actions left.
type listAutomations struct {
	Rules  []automationRule `json:"rules"`
	Limits automationLimits `json:"limits"`
}

type saveAutomationRequest struct {
	Actions []automationAction `json:"actions" doc:"The rule's actions in the order they run: at least one, at most the server setting automation_actions_per_rule (10 by default), at most one move, and at most 3 copies in all rules of the list together."`
}

type automationOrderRequest struct {
	RuleIDs []string `json:"rule_ids" doc:"The ids of all rules of the list in the order they are to run."`
}

// attachListAutomations sets the automation flags of the lists, which all belong to one board.
// A rule without actions (its last action's list or label was deleted) is no rule.
func attachListAutomations(ctx context.Context, db querier, lists []list) error {
	listIDs := make([]string, len(lists))
	for i, l := range lists {
		listIDs[i] = l.ID
	}
	rows, err := db.Query(ctx,
		`SELECT a.list_id, bool_or(`+automationPausedSQL("a", "b", "u", "$2")+`)
		 FROM list_automations a JOIN lists l ON l.id = a.list_id JOIN boards b ON b.id = l.board_id JOIN users u ON u.id = a.updated_by
		 WHERE a.list_id = ANY($1::uuid[]) AND EXISTS (SELECT 1 FROM list_automation_actions x WHERE x.rule_id = a.id)
		 GROUP BY a.list_id`,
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

// readAutomationRules returns the rules of the list in the order they run, leaving out those
// without actions: they are no rules.
func readAutomationRules(ctx context.Context, db querier, boardID, listID string) ([]automationRule, error) {
	rows, err := db.Query(ctx,
		`SELECT a.id, u.id, u.name, u.avatar_color, `+avatarURLColumn("u.")+`, u.is_bot, u.deactivated, board_access_level($2, a.updated_by) < $3,
		        c.id, c.name, c.avatar_color, `+avatarURLColumn("c.")+`, c.is_bot, b.owner_team_id IS NOT NULL, a.needs_review
		 FROM list_automations a JOIN boards b ON b.id = $2 JOIN users u ON u.id = a.updated_by JOIN users c ON c.id = a.created_by
		 WHERE a.list_id = $1 AND EXISTS (SELECT 1 FROM list_automation_actions x WHERE x.rule_id = a.id)
		 ORDER BY a.position`, listID, boardID, int(roleEditor))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := []automationRule{}
	ruleIDs := []string{}
	for rows.Next() {
		var rule automationRule
		var isDeactivated, isNotEditor, isTeamOwned, needsReview bool
		err := rows.Scan(&rule.ID, &rule.UpdatedBy.ID, &rule.UpdatedBy.Name, &rule.UpdatedBy.AvatarColor, &rule.UpdatedBy.AvatarURL, &rule.UpdatedBy.Bot, &isDeactivated, &isNotEditor,
			&rule.CreatedBy.ID, &rule.CreatedBy.Name, &rule.CreatedBy.AvatarColor, &rule.CreatedBy.AvatarURL, &rule.CreatedBy.Bot, &isTeamOwned, &needsReview)
		if err != nil {
			return nil, err
		}
		rule.SetBy = rule.UpdatedBy
		rule.PausedReason = pausedReason(isTeamOwned, needsReview, isDeactivated, isNotEditor)
		rule.Paused = rule.PausedReason != ""
		rules = append(rules, rule)
		ruleIDs = append(ruleIDs, rule.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	actions, err := readAutomationActions(ctx, db, ruleIDs)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		rules[i].Actions = actions[rules[i].ID]
	}
	return rules, nil
}

// readAutomationActions returns the actions of the rules in the order they run, by rule id.
func readAutomationActions(ctx context.Context, db querier, ruleIDs []string) (map[string][]automationAction, error) {
	rows, err := db.Query(ctx,
		`SELECT rule_id, kind, target_list_id, label_id, user_id, days, marker, placement
		 FROM list_automation_actions WHERE rule_id = ANY($1::uuid[]) ORDER BY rule_id, position`, ruleIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	actions := map[string][]automationAction{}
	for rows.Next() {
		var ruleID string
		var a automationAction
		if err := rows.Scan(&ruleID, &a.Kind, &a.ListID, &a.LabelID, &a.UserID, &a.Days, &a.Marker, &a.Placement); err != nil {
			return nil, err
		}
		actions[ruleID] = append(actions[ruleID], a)
	}
	return actions, rows.Err()
}

// readAutomationLimits reads the two settings and adds the fixed number of copies.
func (s *Server) readAutomationLimits(ctx context.Context, q querier) (automationLimits, error) {
	rules, err := readSetting[int](ctx, s, q, settingAutomationRulesPerList)
	if err != nil {
		return automationLimits{}, err
	}
	actionsPerRule, err := readSetting[int](ctx, s, q, settingAutomationActionsPerRule)
	return automationLimits{Rules: rules, ActionsPerRule: actionsPerRule, Copies: s.budgets.AutomationCopiesPerList}, err
}

// checkedAutomationActions validates what needs no database: the number of actions (at most
// actionsPerRule, a server setting that only counts when a rule is saved), the field each kind
// takes and its value; a move or copy without placement goes to the bottom. Ids are returned in
// the database's spelling, markers in their canonical form. What the board decides (does the
// label belong to it, is the person a member) is checked under its lock, in
// requireAutomationTarget.
func (s *Server) checkedAutomationActions(actions []automationAction, actionsPerRule int) ([]automationAction, error) {
	if len(actions) == 0 {
		return nil, badRequest("actions must not be empty; delete the rule to remove it")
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
