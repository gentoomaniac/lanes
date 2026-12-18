package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

// The personal data export, see "Personal data export" in docs/design.md: one JSON file with what
// Lanes stores about the person. Every query is keyed by the person's own id and nothing is
// selected by a board or a team, so no join can bring another person's row in.

const (
	exportFormat  = "lanes-personal-export"
	exportVersion = 1

	// exportBufferBytes is how much of the file is held before it is sent.
	exportBufferBytes = 32 << 10
)

const (
	auditExportStarted   = "account.export_started"
	auditExported        = "account.exported"
	auditExportFailed    = "account.export_failed"
	auditExportCancelled = "account.export_cancelled"
	auditExportRefused   = "account.export_refused"
)

var (
	errExportRunning  = newError(http.StatusTooManyRequests, "another export of yours is still running, wait for it to finish")
	errTooManyExports = newError(http.StatusTooManyRequests, "too many exports started, try again later")
	// errExportTooBig ends an export that would pass the byte cap; no file over it is ever
	// complete.
	errExportTooBig = errors.New("the export is over the byte cap")
)

// exportWriteError is a failed write to the client: the connection broke, the client went away
// or the write deadline passed.
type exportWriteError struct{ error }

func (s *Server) registerPersonalExportRoutes() {
	s.routeAuthed("POST /api/me/export", s.exportPersonalData)
}

// exportPersonalData streams the export. The order is: the session's password confirmation, the
// limits (a start counts only once they let it in), the start row of the audit log (a failing
// write refuses the export, since bytes that were sent cannot be taken back), then the snapshot
// and the stream. Whatever happens after the first byte ends in an end row and an aborted
// connection, so a cut file never looks complete.
func (s *Server) exportPersonalData(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := s.inTx(r.Context(), func(tx pgx.Tx) error { return requireSudoTx(r, tx, me) }); err != nil {
		return err
	}
	leaveGate, err := s.admitPersonalExport(r, me)
	if err != nil {
		return err
	}
	defer leaveGate()

	// The query budget covers the start row too: a stalled insert must not hold the slot.
	lim := s.exportLimits
	ctx, cancel := context.WithTimeout(r.Context(), lim.ExportTimeout)
	defer cancel()
	if err := recordAudit(ctx, s.db, auditEntry{Kind: auditExportStarted, TargetType: auditTargetUser, TargetID: me.ID}); err != nil {
		return err
	}

	// An absolute deadline for the whole response, never extended: a client that reads slowly
	// cannot keep the slot and the snapshot for longer. On HTTP/2 the deadline only queues a
	// stream reset behind a data frame that a client which stopped reading keeps blocked, so the
	// connection is closed as well, as for the anonymous board views.
	writeDeadline := time.Now().Add(lim.ExportWriteTimeout)
	err = http.NewResponseController(w).SetWriteDeadline(writeDeadline)
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Debug().Err(err).Msg("set the write deadline of an export")
	}
	isDone := false
	endWatchdog := closeConnectionAfter(r.Context(), lim.ExportWriteTimeout)
	defer func() { endWatchdog(isDone) }() // also on the abort below, which must end the connection
	now := time.Now().UTC().Truncate(time.Second)
	out := &exportWriter{response: w, maxBytes: lim.ExportMaxBytes}
	out.buffer = bufio.NewWriterSize(countingWriter{out}, exportBufferBytes)
	run := &personalExport{s: s, me: me, out: out, rows: map[string]int{}, truncated: []string{}, now: now}
	// The end row does not follow the request's cancellation, and a failing write is only logged:
	// the start row stands.
	recordEnd := func(kind string, details map[string]any) {
		s.auditRefusal(r.Context(), auditEntry{Kind: kind, TargetType: auditTargetUser, TargetID: me.ID, Details: details})
	}
	err = run.stream(ctx)
	if err == nil {
		isDone = true
		recordEnd(auditExported, map[string]any{"bytes": out.sent, "rows": run.rows, "truncated": run.truncated})
		return nil
	}

	reason := exportFailureReason(r.Context(), err, writeDeadline)
	if reason == "cancelled" {
		recordEnd(auditExportCancelled, map[string]any{"bytes": out.sent})
	} else {
		recordEnd(auditExportFailed, map[string]any{"reason": reason, "bytes": out.sent})
	}
	if !out.hasSentHeader {
		// Nothing went out yet: an ordinary error answer.
		isDone = true
		for _, name := range []string{"Content-Disposition", "Content-Type"} {
			w.Header().Del(name)
		}
		return err
	}
	// The file cannot be taken back; ending the connection makes the client see a broken one.
	panic(http.ErrAbortHandler)
}

// exportFailureReason names why an export ended: the audit reasons of the plan, and "cancelled"
// for a client that went away. A failed write is the write deadline when it has passed (the
// connection is closed then, so the request context is cancelled as well), else the client left.
func exportFailureReason(requestCtx context.Context, err error, writeDeadline time.Time) string {
	var writeErr exportWriteError
	switch {
	case errors.Is(err, errExportTooBig):
		return "bytes_cap"
	case errors.As(err, &writeErr) && !time.Now().Before(writeDeadline):
		return "write_deadline"
	case errors.As(err, &writeErr), requestCtx.Err() != nil:
		return "cancelled"
	}
	return "query"
}

// admitPersonalExport applies the limits of the export and returns the function that gives the
// slot back. A refusal is recorded once per person and hour and reason.
func (s *Server) admitPersonalExport(r *http.Request, me *user) (leave func(), err error) {
	leaveGate, err := s.exports.enter(r.Context(), me.ID)
	if err != nil {
		s.auditExportRefused(r.Context(), me.ID, exportRefusalReason(err))
		return nil, err
	}
	if _, isAllowed, retryAfter := s.exportStarts.reserve(me.ID); !isAllowed {
		leaveGate()
		s.auditExportRefused(r.Context(), me.ID, "limit")
		return nil, &apiError{status: errTooManyExports.status, message: errTooManyExports.message, retryAfter: retryAfter}
	}
	return leaveGate, nil
}

func exportRefusalReason(err error) string {
	if errors.Is(err, errBusy) {
		return "busy"
	}
	return "limit"
}

func (s *Server) auditExportRefused(ctx context.Context, userID, reason string) {
	if !s.exportRefusals.allow(userID+" "+reason, 1) {
		return
	}
	s.auditRefusal(ctx, auditEntry{
		Kind: auditExportRefused, TargetType: auditTargetUser, TargetID: userID, Details: map[string]any{"reason": reason},
	})
}

// exportWriter writes the file to the response and counts what it wrote. The byte cap is checked
// before each element is written, so the element that would pass it is never sent.
type exportWriter struct {
	response http.ResponseWriter
	buffer   *bufio.Writer
	maxBytes int64
	// sent counts the bytes that were accepted for the client, buffered or not.
	sent          int64
	hasSentHeader bool

	item        bytes.Buffer
	needsComma  bool
	arrayHasAny bool
}

// countingWriter sends the buffer's content to the response and starts the response with its
// headers on the first bytes.
type countingWriter struct{ out *exportWriter }

func (c countingWriter) Write(p []byte) (int, error) {
	if !c.out.hasSentHeader {
		c.out.hasSentHeader = true
		c.out.response.WriteHeader(http.StatusOK)
	}
	n, err := c.out.response.Write(p)
	if err != nil {
		err = exportWriteError{err}
	}
	return n, err
}

// put adds bytes to the file unless they would pass the byte cap.
func (e *exportWriter) put(p []byte) error {
	if e.sent+int64(len(p)) > e.maxBytes {
		return errExportTooBig
	}
	e.sent += int64(len(p))
	_, err := e.buffer.Write(p)
	return err
}

func (e *exportWriter) putString(text string) error { return e.put([]byte(text)) }

// encode is the JSON of a value in the buffer of the item, without a trailing newline and
// without the escaping of HTML characters (the file is data, not markup).
func (e *exportWriter) encode(value any) ([]byte, error) {
	e.item.Reset()
	encoder := json.NewEncoder(&e.item)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(e.item.Bytes(), []byte("\n")), nil
}

// key starts the next member of the top-level object.
func (e *exportWriter) key(name string) error {
	if e.needsComma {
		if err := e.putString(","); err != nil {
			return err
		}
	}
	e.needsComma = true
	encoded, err := e.encode(name)
	if err != nil {
		return err
	}
	if err := e.put(encoded); err != nil {
		return err
	}
	return e.putString(":")
}

// field writes a member with a small value.
func (e *exportWriter) field(name string, value any) error {
	if err := e.key(name); err != nil {
		return err
	}
	encoded, err := e.encode(value)
	if err != nil {
		return err
	}
	return e.put(encoded)
}

func (e *exportWriter) beginArray(name string) error {
	if err := e.key(name); err != nil {
		return err
	}
	e.arrayHasAny = false
	return e.putString("[")
}

func (e *exportWriter) element(value any) error {
	encoded, err := e.encode(value)
	if err != nil {
		return err
	}
	if e.arrayHasAny {
		encoded = append([]byte(","), encoded...)
	}
	if err := e.put(encoded); err != nil {
		return err
	}
	e.arrayHasAny = true
	return nil
}

func (e *exportWriter) endArray() error { return e.putString("]") }

// personalExport is one run of the export.
type personalExport struct {
	s   *Server
	me  *user
	out *exportWriter
	tx  pgx.Tx
	now time.Time
	// rows counts the elements written per section, truncated names the sections that were cut at
	// their row cap.
	rows      map[string]int
	truncated []string
}

// stream writes the whole file in one read-only snapshot.
func (x *personalExport) stream(ctx context.Context) error {
	instance, err := getSetting(ctx, x.s.db, settingPublicURL, x.s.cfg.PublicURL)
	if err != nil {
		return err
	}
	x.tx, err = x.s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = x.tx.Rollback(context.WithoutCancel(ctx)) }()

	header := x.out.response.Header()
	header.Set("Content-Type", "application/json")
	header.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="lanes-export-%s.json"`, x.now.Format(time.DateOnly)))
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")

	if err := x.out.putString("{"); err != nil {
		return err
	}
	var instanceURL *string
	if trimmed := strings.TrimRight(instance, "/"); trimmed != "" {
		instanceURL = &trimmed
	}
	for _, step := range []func() error{
		func() error { return x.out.field("format", exportFormat) },
		func() error { return x.out.field("version", exportVersion) },
		func() error { return x.out.field("exported_at", x.now) },
		func() error { return x.out.field("instance", instanceURL) },
		func() error { return x.account(ctx) },
		func() error { return x.linkedLogins(ctx) },
		func() error { return x.pushDevices(ctx) },
		func() error { return x.teams(ctx) },
		func() error { return x.boardMemberships(ctx) },
		func() error { return x.ownedBoards(ctx) },
		func() error { return x.comments(ctx) },
		func() error { return x.chatMessages(ctx) },
		func() error { return x.notifications(ctx) },
		func() error { return x.audit(ctx) },
		func() error { return x.apiTokens(ctx) },
		func() error { return x.sessions(ctx) },
		x.meta,
	} {
		if err := step(); err != nil {
			return err
		}
	}
	if err := x.out.putString("}"); err != nil {
		return err
	}
	return x.out.buffer.Flush()
}

// exportedRows streams the rows of a query as the array name. With a rowCap the query is
// limited to one more row than that: that row is never written and marks the section as cut,
// which is then closed properly and flagged as <name>_truncated.
func exportedRows[T any](ctx context.Context, x *personalExport, name string, rowCap int, sql string, scan pgx.RowToFunc[T], args ...any) error {
	if rowCap > 0 {
		sql += " LIMIT " + strconv.Itoa(rowCap+1)
	}
	rows, err := x.tx.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if err := x.out.beginArray(name); err != nil {
		return err
	}
	count, isCut := 0, false
	for rows.Next() {
		if rowCap > 0 && count == rowCap {
			isCut = true
			break
		}
		item, err := scan(rows)
		if err != nil {
			return err
		}
		if err := x.out.element(item); err != nil {
			return err
		}
		count++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := x.out.endArray(); err != nil {
		return err
	}
	x.rows[name] = count
	if isCut {
		x.truncated = append(x.truncated, name)
		return x.out.field(name+"_truncated", true)
	}
	return nil
}

// exportMeta is the last member of the file. complete stays the last key: a file without it was
// cut.
type exportMeta struct {
	Rows      map[string]int `json:"rows"`
	Truncated []string       `json:"truncated"`
	Notes     []string       `json:"notes"`
	Complete  bool           `json:"complete"`
}

// exportNotes say what the file leaves out on purpose.
var exportNotes = []string{
	"This is not a board export: boards, cards, descriptions, attachments and reactions are not included.",
	"Your personal inbox is not included.",
	"Comments and chat messages on boards and channels you can no longer read are not included.",
	"Other people appear nowhere, not even by name.",
}

func (x *personalExport) meta() error {
	return x.out.field("meta", exportMeta{
		Rows: x.rows, Truncated: x.truncated, Notes: exportNotes, Complete: true,
	})
}
