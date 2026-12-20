package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools of a list's automation rules, see "List automation" in docs/design.md. They only call
// the API with the caller's token, which decides who may change a rule (editors, not bots).

func registerListAutomationTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "list_automations",
		"Read the automation rules of a list in the order they run, with the limits that apply when saving one. A rule runs its actions when a card is added to the list "+
			"(created in it or moved into it from another list). Give the list by id, or by title together with its board.", true, listAutomations)
	addTool(server, clients, "add_automation",
		"Add a rule at the end of a list's rules; you become the person whose rights it runs with. Editors only, and not for bots. "+
			"Give the list by id, or by title together with its board. "+actionRules, false, addAutomation)
	addTool(server, clients, "update_automation",
		"Replace the actions of a rule (find its id with list_automations); you become the person whose rights it runs with. Editors only, and not for bots. "+actionRules,
		false, updateAutomation)
	addTool(server, clients, "order_automations",
		"Set the order the rules of a list run in: rule_ids must name all rules of the list, each once. Editors only, and not for bots.", false, orderAutomations)
	addTool(server, clients, "delete_automation",
		"Remove a rule (find its id with list_automations). Editors only.", false, deleteAutomation)
}

const actionRules = "The actions run in the order given. Each has a kind: move or copy (to the list `list_id` of this board, at the `placement` top or bottom, bottom by default), " +
	"add_label or remove_label (`label_id`), add_member (`user_id`), set_due (`days`, 0 to 365, from when the rule runs), " +
	"clear_due, complete_due, archive, set_marker (`marker`, one emoji) or clear_marker. " +
	"At most one move per rule; the server also limits the actions per rule, the rules per list and the copies per list (list_automations shows the limits). " +
	"`list_id`, `label_id` and `user_id` take an id, or a list title, a label name or a member's name, email or \"me\" together with `board`."

// automationAction is an action of a rule, as the API reads and answers it.
type automationAction struct {
	Kind      string  `json:"kind"`
	ListID    *string `json:"list_id,omitempty" jsonschema:"move and copy: the target list, by id or by title"`
	LabelID   *string `json:"label_id,omitempty" jsonschema:"add_label and remove_label: the label, by id or by name"`
	UserID    *string `json:"user_id,omitempty" jsonschema:"add_member: a member of the board, by id, name, email or \"me\""`
	Days      *int    `json:"days,omitempty" jsonschema:"set_due: the due date is this many days from when the rule runs"`
	Marker    *string `json:"marker,omitempty" jsonschema:"set_marker: one emoji"`
	Placement *string `json:"placement,omitempty" jsonschema:"move and copy: top or bottom"`
}

type automationPersonOut struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Bot  bool   `json:"bot,omitempty"`
}

// automationActionOut is an action as a tool shows it: with the names of the list and the label
// its ids point to, when the board is known.
type automationActionOut struct {
	automationAction
	ListTitle string `json:"list_title,omitempty" jsonschema:"move and copy: the title of the target list"`
	LabelName string `json:"label_name,omitempty" jsonschema:"add_label and remove_label: the name of the label, or its colour when it has no name"`
}

type automationRuleOut struct {
	ID           string                `json:"id"`
	Actions      []automationActionOut `json:"actions" jsonschema:"in the order they run"`
	CreatedBy    automationPersonOut   `json:"created_by" jsonschema:"saved the rule first"`
	UpdatedBy    automationPersonOut   `json:"updated_by" jsonschema:"saved the rule last; the rule runs with their rights"`
	Paused       bool                  `json:"paused" jsonschema:"the rule does not run"`
	PausedReason string                `json:"paused_reason,omitempty" jsonschema:"editors only: inactive (the person who saved it is deactivated), not_editor (they can no longer edit the board) or needs_review (saving it again starts it)"`
}

type automationLimitsOut struct {
	Rules          int `json:"rules" jsonschema:"the most rules a list may have"`
	ActionsPerRule int `json:"actions_per_rule" jsonschema:"the most actions a rule may have"`
	Copies         int `json:"copies" jsonschema:"the most copy actions the rules of a list may have together"`
}

type listAutomationsOut struct {
	Rules  []automationRuleOut `json:"rules" jsonschema:"in the order they run"`
	Limits automationLimitsOut `json:"limits"`
}

// removedOut says what a delete tool removed, since the API answers it with nothing.
type removedOut struct {
	ID string `json:"id"`
}

type listAutomationsIn struct {
	List  string `json:"list" jsonschema:"list id or title"`
	Board string `json:"board,omitempty" jsonschema:"board id, slug or title; needed when the list is given by title; with it the rules name their target lists and labels"`
}

func listAutomations(ctx context.Context, c *Client, in listAutomationsIn) (listAutomationsOut, error) {
	list, err := c.findList(ctx, in.Board, in.List)
	if err != nil {
		return listAutomationsOut{}, err
	}
	var out listAutomationsOut
	if err := c.get(ctx, "/api/lists/"+list.ID+"/automations", nil, &out); err != nil {
		return out, err
	}
	board := &boardLookup{client: c, ref: in.Board}
	for i := range out.Rules {
		if err := board.nameActionTargets(ctx, &out.Rules[i]); err != nil {
			return out, err
		}
	}
	return out, nil
}

type addAutomationIn struct {
	List    string             `json:"list" jsonschema:"list id or title"`
	Board   string             `json:"board,omitempty" jsonschema:"board id, slug or title; needed when the list is given by title, or an action names a list, label or member"`
	Actions []automationAction `json:"actions"`
}

func addAutomation(ctx context.Context, c *Client, in addAutomationIn) (automationRuleOut, error) {
	list, err := c.findList(ctx, in.Board, in.List)
	if err != nil {
		return automationRuleOut{}, err
	}
	board := &boardLookup{client: c, ref: in.Board}
	actions, err := board.resolveActionTargets(ctx, in.Actions)
	if err != nil {
		return automationRuleOut{}, err
	}
	var rule automationRuleOut
	if err := c.post(ctx, "/api/lists/"+list.ID+"/automations", map[string]any{"actions": actions}, &rule); err != nil {
		return automationRuleOut{}, err
	}
	return rule, board.nameActionTargets(ctx, &rule)
}

type updateAutomationIn struct {
	RuleID  string             `json:"rule_id"`
	Board   string             `json:"board,omitempty" jsonschema:"board id, slug or title; needed when an action names a list, label or member"`
	Actions []automationAction `json:"actions" jsonschema:"all the rule's actions; they replace the old ones"`
}

func updateAutomation(ctx context.Context, c *Client, in updateAutomationIn) (automationRuleOut, error) {
	if err := requireID("rule_id", in.RuleID); err != nil {
		return automationRuleOut{}, err
	}
	board := &boardLookup{client: c, ref: in.Board}
	actions, err := board.resolveActionTargets(ctx, in.Actions)
	if err != nil {
		return automationRuleOut{}, err
	}
	var rule automationRuleOut
	if err := c.putJSON(ctx, "/api/automations/"+in.RuleID, map[string]any{"actions": actions}, &rule); err != nil {
		return automationRuleOut{}, err
	}
	return rule, board.nameActionTargets(ctx, &rule)
}

type orderAutomationsIn struct {
	List    string   `json:"list" jsonschema:"list id or title"`
	Board   string   `json:"board,omitempty" jsonschema:"board id, slug or title; needed when the list is given by title"`
	RuleIDs []string `json:"rule_ids" jsonschema:"the ids of all rules of the list, in the order they are to run"`
}

func orderAutomations(ctx context.Context, c *Client, in orderAutomationsIn) (listAutomationsOut, error) {
	list, err := c.findList(ctx, in.Board, in.List)
	if err != nil {
		return listAutomationsOut{}, err
	}
	var out listAutomationsOut
	if err := c.putJSON(ctx, "/api/lists/"+list.ID+"/automations/order", map[string]any{"rule_ids": in.RuleIDs}, &out); err != nil {
		return out, err
	}
	board := &boardLookup{client: c, ref: in.Board}
	for i := range out.Rules {
		if err := board.nameActionTargets(ctx, &out.Rules[i]); err != nil {
			return out, err
		}
	}
	return out, nil
}

type deleteAutomationIn struct {
	RuleID string `json:"rule_id"`
}

func deleteAutomation(ctx context.Context, c *Client, in deleteAutomationIn) (removedOut, error) {
	if err := requireID("rule_id", in.RuleID); err != nil {
		return removedOut{}, err
	}
	if err := c.delete(ctx, "/api/automations/"+in.RuleID); err != nil {
		return removedOut{}, err
	}
	return removedOut{ID: in.RuleID}, nil
}

// boardLookup reads the board a tool names once, and only when a list, label or member of it is
// needed.
type boardLookup struct {
	client *Client
	ref    string
	view   *apiBoardView
}

func (b *boardLookup) read(ctx context.Context) (*apiBoardView, error) {
	if b.view != nil {
		return b.view, nil
	}
	boardID, err := b.client.resolveBoard(ctx, b.ref)
	if err != nil {
		return nil, err
	}
	b.view, err = b.client.board(ctx, boardID)
	return b.view, err
}

// actionTarget is what an action may name by title, name, email or "me": a list, a label or a member.
type actionTarget struct {
	ref  func(*automationAction) **string
	find func(ctx context.Context, c *Client, board *apiBoardView, ref string) (id string, err error)
}

var actionTargets = []actionTarget{
	{
		ref: func(a *automationAction) **string { return &a.ListID },
		find: func(_ context.Context, _ *Client, board *apiBoardView, ref string) (string, error) {
			list, err := board.findList(ref)
			return list.ID, err
		},
	},
	{
		ref: func(a *automationAction) **string { return &a.LabelID },
		find: func(_ context.Context, _ *Client, board *apiBoardView, ref string) (string, error) {
			ids, err := board.labelIDs([]string{ref})
			if err != nil {
				return "", err
			}
			return ids[0], nil
		},
	},
	{
		ref: func(a *automationAction) **string { return &a.UserID },
		find: func(ctx context.Context, c *Client, board *apiBoardView, ref string) (string, error) {
			ids, err := c.memberIDs(ctx, board, []string{ref})
			if err != nil {
				return "", err
			}
			return ids[0], nil
		},
	},
}

// resolveActionTargets turns the lists, labels and members that actions name by title, name,
// email or "me" into ids, with the resolvers of the other tools.
func (b *boardLookup) resolveActionTargets(ctx context.Context, actions []automationAction) ([]automationAction, error) {
	resolved := make([]automationAction, len(actions))
	copy(resolved, actions)
	for i := range resolved {
		for _, target := range actionTargets {
			ref := target.ref(&resolved[i])
			if *ref == nil || isID(**ref) {
				continue
			}
			if b.ref == "" {
				return nil, errors.New("a list, label or member given by name needs its board")
			}
			view, err := b.read(ctx)
			if err != nil {
				return nil, err
			}
			id, err := target.find(ctx, b.client, view, **ref)
			if err != nil {
				return nil, fmt.Errorf("action %d: %w", i+1, err)
			}
			*ref = &id
		}
	}
	return resolved, nil
}

// nameActionTargets adds the title of the target list and the name of the label to the actions of
// a rule. No route tells a list's board, so without one given there are no names.
func (b *boardLookup) nameActionTargets(ctx context.Context, rule *automationRuleOut) error {
	if b.ref == "" {
		return nil
	}
	view, err := b.read(ctx)
	if err != nil {
		return err
	}
	for i := range rule.Actions {
		action := &rule.Actions[i]
		if action.ListID != nil {
			action.ListTitle = view.listTitle(*action.ListID)
		}
		if action.LabelID != nil {
			for _, label := range view.Labels {
				if label.ID == *action.LabelID {
					action.LabelName = labelText(label)
				}
			}
		}
	}
	return nil
}
