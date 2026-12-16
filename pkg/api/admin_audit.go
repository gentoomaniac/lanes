package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	auditPageSize    = 50
	auditMaxPageSize = 200
)

// auditActor is who did it, as the admin tab shows: the account by its current name.
type auditActor struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type auditRow struct {
	ID int64     `json:"id"`
	At time.Time `json:"at"`
	// Actor is null for a visitor who was not logged in, and for an account that is gone.
	Actor      *auditActor    `json:"actor"`
	ActorKind  string         `json:"actor_kind" enum:"person,bot,token,anonymous"`
	Address    string         `json:"address"`
	Kind       string         `json:"kind"`
	TargetType string         `json:"target_type"`
	TargetID   string         `json:"target_id"`
	Details    map[string]any `json:"details"`
}

func (s *Server) registerAdminAuditRoutes() {
	s.routeAuthed("GET /api/admin/audit-log", s.listAuditLog)
}

// parseAuditCursor reads "<time in microseconds>.<row id>" as the list returns it.
func parseAuditCursor(cursor string) (time.Time, int64, error) {
	micros, rowID, found := strings.Cut(cursor, ".")
	at, atErr := strconv.ParseInt(micros, 10, 64)
	id, idErr := strconv.ParseInt(rowID, 10, 64)
	if !found || atErr != nil || idErr != nil {
		return time.Time{}, 0, badRequest("invalid cursor")
	}
	return time.UnixMicro(at), id, nil
}

// listAuditLog pages through the audit log, newest first. Filters: actor (a user id), kind (a
// kind, or a family with its dot such as "auth."), target_type, target_id, from and to (RFC 3339;
// from is included, to is not).
func (s *Server) listAuditLog(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	query := r.URL.Query()
	limit, err := pageLimit(r, auditPageSize, auditMaxPageSize)
	if err != nil {
		return err
	}
	var conditions []string
	var args []any
	add := func(condition string, arg any) {
		args = append(args, arg)
		conditions = append(conditions, strings.ReplaceAll(condition, "?", "$"+strconv.Itoa(len(args))))
	}
	if actor := query.Get("actor"); actor != "" {
		actor, err := parseID(actor)
		if err != nil {
			return err
		}
		add(`a.actor_id = ?`, actor)
	}
	if kind := query.Get("kind"); strings.HasSuffix(kind, ".") {
		add(`a.kind LIKE ? || '%'`, escapeLike(kind))
	} else if kind != "" {
		add(`a.kind = ?`, kind)
	}
	if targetType := query.Get("target_type"); targetType != "" {
		add(`a.target_type = ?`, targetType)
	}
	if targetID := query.Get("target_id"); targetID != "" {
		add(`a.target_id = ?`, strings.ToLower(targetID))
	}
	for _, bound := range []struct{ param, condition string }{{"from", `a.at >= ?`}, {"to", `a.at < ?`}} {
		if raw := query.Get(bound.param); raw != "" {
			at, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return badRequest(bound.param + " must be a time like 2026-12-31T17:00:00Z")
			}
			add(bound.condition, at)
		}
	}
	if cursor := query.Get("cursor"); cursor != "" {
		at, id, err := parseAuditCursor(cursor)
		if err != nil {
			return err
		}
		args = append(args, at, id)
		conditions = append(conditions, fmt.Sprintf(`(a.at, a.id) < ($%d, $%d)`, len(args)-1, len(args)))
	}
	where := ""
	if len(conditions) > 0 {
		where = ` WHERE ` + strings.Join(conditions, ` AND `)
	}

	// One extra row tells whether there is a next page.
	var rows []auditRow
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		found, err := tx.Query(r.Context(),
			`SELECT a.id, a.at, a.actor_id, u.name, u.email, a.actor_kind, a.address, a.kind, a.target_type, a.target_id, a.details
			 FROM audit_log a LEFT JOIN users u ON u.id = a.actor_id`+where+
				` ORDER BY a.at DESC, a.id DESC LIMIT `+strconv.Itoa(limit+1), args...)
		if err != nil {
			return err
		}
		rows, err = pgx.CollectRows(found, func(row pgx.CollectableRow) (auditRow, error) {
			var entry auditRow
			var actorID, actorName, actorEmail *string
			err := row.Scan(&entry.ID, &entry.At, &actorID, &actorName, &actorEmail, &entry.ActorKind, &entry.Address,
				&entry.Kind, &entry.TargetType, &entry.TargetID, &entry.Details)
			if actorID != nil && actorName != nil && actorEmail != nil {
				entry.Actor = &auditActor{ID: *actorID, Name: *actorName, Email: *actorEmail}
			}
			return entry, err
		})
		return err
	})
	if err != nil {
		return err
	}
	if rows == nil {
		rows = []auditRow{}
	}

	page := struct {
		Entries    []auditRow `json:"entries"`
		NextCursor *string    `json:"next_cursor"`
	}{Entries: rows}
	if len(rows) > limit {
		page.Entries = rows[:limit]
		last := page.Entries[limit-1]
		cursor := fmt.Sprintf("%d.%d", last.At.UnixMicro(), last.ID)
		page.NextCursor = &cursor
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}
