package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
)

// The routes of the rules of a list; see "List automation" in docs/design.md. Every change of a
// rule is made by an editor under the board lock, and one request changes one rule and one set_by.

func (s *Server) registerListAutomationRoutes() {
	s.routeAuthed("GET /api/lists/{id}/automations", s.getListAutomations)
	s.routeAuthed("POST /api/lists/{id}/automations", peopleOnly(s.createAutomationRule))
	s.routeAuthed("PUT /api/lists/{id}/automations/order", peopleOnly(s.putAutomationOrder))
	s.routeAuthed("PUT /api/automations/{id}", peopleOnly(s.putAutomationRule))
	s.routeAuthed("DELETE /api/automations/{id}", s.deleteAutomationRule)

	// The routes of the time of one rule per list, until the dialog uses the ones above: they
	// act on the first rule of the list.
	s.routeAuthed("GET /api/lists/{id}/automation", s.getFirstAutomationRule)
	s.routeAuthed("PUT /api/lists/{id}/automation", peopleOnly(s.putFirstAutomationRule))
	s.routeAuthed("DELETE /api/lists/{id}/automation", s.deleteFirstAutomationRule)
}

// withoutPausedReason keeps what only editors may know out of the rule.
func (rule automationRule) withoutPausedReason() automationRule {
	rule.PausedReason = ""
	return rule
}

// readableAutomationRules is what a member of the board may see of the list's rules.
func (s *Server) readableAutomationRules(r *http.Request, me *user, listID string) ([]automationRule, boardRole, string, error) {
	// The rules name people, so readers of a public board do not get them.
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleViewer)
	if err != nil {
		return nil, roleNone, "", err
	}
	rules, err := readAutomationRules(r.Context(), s.db, boardID, listID)
	if err != nil {
		return nil, roleNone, "", err
	}
	role, err := boardRoleOf(r.Context(), s.db, me.ID, boardID)
	if err != nil {
		return nil, roleNone, "", err
	}
	if role < roleEditor {
		for i := range rules {
			rules[i] = rules[i].withoutPausedReason()
		}
	}
	return rules, role, boardID, nil
}

func (s *Server) getListAutomations(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	rules, _, _, err := s.readableAutomationRules(r, me, listID)
	if err != nil {
		return err
	}
	limits, err := s.readAutomationLimits(r.Context(), s.db)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, listAutomations{Rules: rules, Limits: limits})
	return nil
}

func (s *Server) createAutomationRule(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var body saveAutomationRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	saved, err := s.saveAutomationRule(r, me, boardID, listID, "", body.Actions)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) putAutomationRule(w http.ResponseWriter, r *http.Request, me *user) error {
	ruleID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindRule, ruleID, roleEditor)
	if err != nil {
		return err
	}
	var body saveAutomationRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	var listID string
	if err := s.db.QueryRow(r.Context(), `SELECT list_id FROM list_automations WHERE id = $1`, ruleID).Scan(&listID); err != nil {
		return err
	}
	saved, err := s.saveAutomationRule(r, me, boardID, listID, ruleID, body.Actions)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// saveAutomationRule makes the rule at the end of the list (ruleID empty) or replaces the actions
// of the rule, and makes the caller its setter. It checks the limits, the actions and what they
// name under the board lock, where nothing can change them.
func (s *Server) saveAutomationRule(r *http.Request, me *user, boardID, listID, ruleID string, requested []automationAction) (automationRule, error) {
	ctx := r.Context()
	limits, err := s.readAutomationLimits(ctx, s.db)
	if err != nil {
		return automationRule{}, err
	}
	actions, err := s.checkedAutomationActions(requested, limits.ActionsPerRule)
	if err != nil {
		return automationRule{}, err
	}
	// The added people are locked like the target of addCardMember: the insert and the retired
	// bot check need the row stable.
	users := rowLocks{}
	for _, action := range actions {
		if action.UserID != nil {
			users.raise(*action.UserID, lockShare)
		}
	}
	var saved automationRule
	err = s.inTxPlanned(ctx, txPlan{Users: users, Boards: []string{boardID}}, func(tx pgx.Tx) error {
		var isListThere bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM lists WHERE id = $1)`, listID).Scan(&isListThere); err != nil {
			return err
		}
		if !isListThere {
			return errNotFound
		}
		for i, action := range actions {
			if err := requireAutomationTarget(ctx, tx, boardID, listID, i, action); err != nil {
				return err
			}
		}
		if ruleID == "" {
			// A rule whose last action went with its list or label is no rule and does not count.
			if err := deleteEmptyAutomationRules(ctx, tx, listID); err != nil {
				return err
			}
			var rules int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM list_automations WHERE list_id = $1`, listID).Scan(&rules); err != nil {
				return err
			}
			if rules >= limits.Rules {
				return badRequest(fmt.Sprintf("at most %d rules are allowed here", limits.Rules))
			}
		}
		// The copies of the other rules count too: one arrival makes the copies of all of them.
		var otherCopies int
		err := tx.QueryRow(ctx,
			`SELECT count(*) FROM list_automation_actions x JOIN list_automations a ON a.id = x.rule_id
			 WHERE a.list_id = $1 AND x.kind = $2 AND a.id::text <> $3`, listID, automationCopy, ruleID).Scan(&otherCopies)
		if err != nil {
			return err
		}
		copies := otherCopies
		for _, action := range actions {
			if action.Kind == automationCopy {
				copies++
			}
		}
		if copies > limits.Copies {
			return badRequest(fmt.Sprintf("at most %d copies are allowed in the rules of a list together", limits.Copies))
		}

		if ruleID == "" {
			err = tx.QueryRow(ctx,
				`INSERT INTO list_automations (list_id, position, set_by)
				 VALUES ($1, (SELECT coalesce(max(position) + 1, 0) FROM list_automations WHERE list_id = $1), $2) RETURNING id`,
				listID, me.ID).Scan(&ruleID)
		} else {
			err = replaceAutomationRule(ctx, tx, ruleID, me.ID)
		}
		if err != nil {
			return err
		}
		for position, action := range actions {
			_, err := tx.Exec(ctx,
				`INSERT INTO list_automation_actions (rule_id, position, kind, target_list_id, label_id, user_id, days, marker, placement)
				 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
				ruleID, position, action.Kind, action.ListID, action.LabelID, action.UserID, action.Days, action.Marker, action.Placement)
			if err != nil {
				return err
			}
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventListUpdated, ListID: listID}); err != nil {
			return err
		}
		rules, err := readAutomationRules(ctx, tx, boardID, listID)
		if err != nil {
			return err
		}
		saved, err = automationRuleWithID(rules, ruleID)
		return err
	})
	return saved, err
}

// replaceAutomationRule makes the person the rule's setter and removes its actions, which the
// caller writes again. A rule that is gone is a 404.
func replaceAutomationRule(ctx context.Context, tx pgx.Tx, ruleID, setByID string) error {
	tag, err := tx.Exec(ctx, `UPDATE list_automations SET set_by = $2, updated_at = now() WHERE id = $1`, ruleID, setByID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	_, err = tx.Exec(ctx, `DELETE FROM list_automation_actions WHERE rule_id = $1`, ruleID)
	return err
}

func automationRuleWithID(rules []automationRule, ruleID string) (automationRule, error) {
	for _, rule := range rules {
		if rule.ID == ruleID {
			return rule, nil
		}
	}
	return automationRule{}, errNotFound
}

// deleteEmptyAutomationRules removes the rules of the list whose last action went with its list
// or label. The listing hides them, so nobody could name them.
func deleteEmptyAutomationRules(ctx context.Context, tx pgx.Tx, listID string) error {
	_, err := tx.Exec(ctx,
		`DELETE FROM list_automations a WHERE a.list_id = $1
		 AND NOT EXISTS (SELECT 1 FROM list_automation_actions x WHERE x.rule_id = a.id)`, listID)
	return err
}

func (s *Server) deleteAutomationRule(w http.ResponseWriter, r *http.Request, me *user) error {
	ruleID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindRule, ruleID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var listID string
		err := tx.QueryRow(r.Context(), `DELETE FROM list_automations WHERE id = $1 RETURNING list_id`, ruleID).Scan(&listID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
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

func (s *Server) putAutomationOrder(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var body automationOrderRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	ruleIDs := make([]string, len(body.RuleIDs))
	for i, ruleID := range body.RuleIDs {
		if ruleIDs[i], err = parseID(ruleID); err != nil {
			return badRequest("rule_ids must be ids")
		}
	}
	positions := make([]int, len(ruleIDs))
	for i := range positions {
		positions[i] = i
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if err := deleteEmptyAutomationRules(r.Context(), tx, listID); err != nil {
			return err
		}
		existing, err := queryIDs(r.Context(), tx, `SELECT id::text FROM list_automations WHERE list_id = $1`, listID)
		if err != nil {
			return err
		}
		if sorted := slices.Sorted(slices.Values(ruleIDs)); !slices.Equal(sorted, existing) {
			return badRequest("rule_ids must be exactly the rules of this list, each once")
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE list_automations a SET position = n.position
			 FROM unnest($1::uuid[], $2::int[]) AS n(id, position) WHERE a.id = n.id`, ruleIDs, positions)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventListUpdated, ListID: listID})
	})
	if err != nil {
		return err
	}
	return s.getListAutomations(w, r, me)
}

// The routes of one rule per list.

// getFirstAutomationRule answers 404 when the list has no rule.
func (s *Server) getFirstAutomationRule(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	rules, _, _, err := s.readableAutomationRules(r, me, listID)
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		return errNotFound
	}
	writeJSON(w, http.StatusOK, rules[0])
	return nil
}

// putFirstAutomationRule replaces the first rule of the list, or makes one.
func (s *Server) putFirstAutomationRule(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var body saveAutomationRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	rules, err := readAutomationRules(r.Context(), s.db, boardID, listID)
	if err != nil {
		return err
	}
	firstRuleID := ""
	if len(rules) > 0 {
		firstRuleID = rules[0].ID
	}
	saved, err := s.saveAutomationRule(r, me, boardID, listID, firstRuleID, body.Actions)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// deleteFirstAutomationRule removes the first rule of the list; 204 also when there is none.
func (s *Server) deleteFirstAutomationRule(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(),
			`DELETE FROM list_automations WHERE id = (SELECT id FROM list_automations WHERE list_id = $1 ORDER BY position LIMIT 1)`, listID)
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
