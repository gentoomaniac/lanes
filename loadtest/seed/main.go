// Command seed fills an empty, migrated Lanes database with a deterministic instance at the scale
// target of docs/design.md (about a thousand users, thousands of boards, tens of thousands of
// cards) and writes the credentials of the seeded people for the load test.
//
// The data goes in with COPY, the way the API would have written it: boards come with their
// chat channel (a trigger) and slug (claim_board_slug), access comes from team ownership, board
// members and the "instance" visibility, so the access filtering of every query is exercised.
// The shape (who is where, how many cards per board) is the same for the same -seed; only the
// session secrets and tokens are random, and they are written to -out, never to the database in
// the clear.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	mrand "math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// uuid is the text form, which pgx encodes for uuid columns and scans back.
type uuid = string

// credential is one seeded person as the k6 script needs it. Token is set for the share of
// people who also use the API and MCP.
type credential struct {
	Email   string `json:"email"`
	Session string `json:"session"`
	Token   string `json:"token,omitempty"`
}

type board struct {
	id           uuid
	title        string
	participants []int // indexes of the users who can write
	lists        []uuid
	cards        []uuid
	labels       []uuid
}

type seeder struct {
	rng  *mrand.Rand
	conn *pgx.Conn
	ctx  context.Context
	base time.Time // "now" of the seeded history, fixed so that the same seed gives the same rows

	users  []uuid
	teams  []uuid
	boards []*board
}

var words = strings.Fields(`login signup invoice dashboard export import billing mobile search filter report
	payment onboarding settings webhook upload backup email notification profile permission timeline
	calendar sprint release roadmap budget contract audit migration cache latency pipeline deploy
	review design prototype feedback survey pricing support ticket refund shipping inventory vendor
	hiring training holiday travel meeting agenda minutes policy security incident monitoring alert`)

var listTitles = []string{"Backlog", "To do", "Doing", "Review", "Done", "Later"}

func main() {
	dsn := flag.String("db", "", "database of a migrated, empty Lanes instance (no default, so that a DATABASE_URL of the real app is never used by accident)")
	out := flag.String("out", "", "directory that receives users.json")
	seed := flag.Int64("seed", 1, "seed of the data shape")
	userCount := flag.Int("users", 1000, "people")
	boardCount := flag.Int("boards", 3000, "boards")
	flag.Parse()
	if *dsn == "" || *out == "" {
		log.Fatal("seed: -db and -out are required")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, *dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close(ctx)
	var existingUsers int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&existingUsers); err != nil {
		log.Fatal(err)
	}
	if existingUsers > 0 {
		log.Fatalf("seed: refusing to seed a database that already has %d users", existingUsers)
	}
	s := &seeder{
		rng: mrand.New(mrand.NewSource(*seed)), conn: conn, ctx: ctx,
		base: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	}
	started := time.Now()
	creds := s.seedPeople(*userCount)
	s.seedTeams(*userCount / 12)
	s.seedBoards(*boardCount)
	s.seedContent()
	s.seedChat()
	s.seedNotifications()
	s.finish()
	raw, err := json.Marshal(creds)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(*out, "users.json"), raw, 0o600); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("seeded %d users, %d boards in %s\n", *userCount, *boardCount, time.Since(started).Round(time.Second))
}

func (s *seeder) newID() uuid {
	var raw [16]byte
	for i := range raw {
		raw[i] = byte(s.rng.Intn(256))
	}
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	h := hex.EncodeToString(raw[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func (s *seeder) copyRows(table string, columns []string, rows [][]any) {
	_, err := s.conn.CopyFrom(s.ctx, pgx.Identifier{table}, columns, pgx.CopyFromRows(rows))
	if err != nil {
		log.Fatalf("seed %s: %v", table, err)
	}
	fmt.Printf("  %-18s %7d rows\n", table, len(rows))
}

func (s *seeder) exec(sql string, args ...any) {
	if _, err := s.conn.Exec(s.ctx, sql, args...); err != nil {
		log.Fatalf("seed: %v\n%s", err, sql)
	}
}

func (s *seeder) sentence(minWords, maxWords int) string {
	n := minWords + s.rng.Intn(maxWords-minWords+1)
	parts := make([]string, n)
	for i := range parts {
		parts[i] = words[s.rng.Intn(len(words))]
	}
	text := strings.Join(parts, " ")
	return strings.ToUpper(text[:1]) + text[1:]
}

func (s *seeder) paragraph() string {
	var sentences []string
	for range 1 + s.rng.Intn(4) {
		sentences = append(sentences, s.sentence(6, 16)+".")
	}
	return strings.Join(sentences, " ")
}

func (s *seeder) ago(maxDays int) time.Time {
	return s.base.Add(-time.Duration(s.rng.Int63n(int64(maxDays) * 24 * int64(time.Hour))))
}

func randomSecret(prefix string) string {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		log.Fatal(err)
	}
	return prefix + hex.EncodeToString(raw)
}

func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// seedPeople makes the users with a session each, and an API token for every tenth, who stand
// for the people that use agents (MCP).
func (s *seeder) seedPeople(count int) []credential {
	var users, sessions, tokens [][]any
	creds := make([]credential, count)
	for i := range count {
		id := s.newID()
		s.users = append(s.users, id)
		email := fmt.Sprintf("person%04d@load.test", i)
		users = append(users, []any{id, email, fmt.Sprintf("Person %04d", i), "!not-a-password-hash", s.ago(400), s.ago(3)})
		creds[i] = credential{Email: email, Session: randomSecret("ldsess")}
		sessions = append(sessions, []any{hash(creds[i].Session), id, time.Now().Add(24 * time.Hour)})
		if i%10 == 0 {
			creds[i].Token = randomSecret("lanes_")
			tokens = append(tokens, []any{id, "load test", hash(creds[i].Token), creds[i].Token[:10]})
		}
	}
	s.copyRows("users", []string{"id", "email", "name", "password_hash", "created_at", "last_active_at"}, users)
	s.copyRows("sessions", []string{"token_hash", "user_id", "expires_at"}, sessions)
	s.copyRows("api_tokens", []string{"user_id", "name", "token_hash", "prefix"}, tokens)
	return creds
}

// seedTeams puts every person into one team on average (teams of about 12).
func (s *seeder) seedTeams(count int) {
	var teams, members [][]any
	for t := range count {
		id := s.newID()
		s.teams = append(s.teams, id)
		teams = append(teams, []any{id, fmt.Sprintf("Team %03d", t), s.ago(380)})
		for rank, u := range s.rng.Perm(len(s.users))[:8+s.rng.Intn(9)] {
			role := "member"
			if rank == 0 {
				role = "owner"
			} else if rank == 1 {
				role = "admin"
			}
			members = append(members, []any{id, s.users[u], role})
		}
	}
	s.copyRows("teams", []string{"id", "name", "created_at"}, teams)
	s.copyRows("team_members", []string{"team_id", "user_id", "role"}, members)
}

// teamMemberIndexes reads who is in which team, for the participants of team boards.
func (s *seeder) teamMemberIndexes() map[uuid][]int {
	index := make(map[uuid]int, len(s.users))
	for i, id := range s.users {
		index[id] = i
	}
	rows, err := s.conn.Query(s.ctx, `SELECT team_id, user_id FROM team_members ORDER BY team_id, user_id`)
	if err != nil {
		log.Fatal(err)
	}
	defer rows.Close()
	members := map[uuid][]int{}
	for rows.Next() {
		var team, user uuid
		if err := rows.Scan(&team, &user); err != nil {
			log.Fatal(err)
		}
		members[team] = append(members[team], index[user])
	}
	return members
}

// seedBoards makes 40% personal and 60% team boards; 3% are visible to every logged-in person
// ("instance"). Personal boards are shared with a few others, team boards have a few guests.
func (s *seeder) seedBoards(count int) {
	teamMembers := s.teamMemberIndexes()
	var rows, members [][]any
	for i := range count {
		b := &board{id: s.newID(), title: fmt.Sprintf("%s %s %d", s.sentence(1, 1), s.sentence(1, 1), i)}
		visibility := "members"
		if s.rng.Intn(100) < 3 {
			visibility = "instance"
		}
		created := s.ago(380)
		var ownerUser, ownerTeam any
		var createdBy uuid
		var guestCount int
		if s.rng.Intn(100) < 40 {
			owner := s.rng.Intn(len(s.users))
			ownerUser, createdBy = s.users[owner], s.users[owner]
			b.participants = []int{owner}
			guestCount = 2 + s.rng.Intn(5)
		} else {
			team := s.teams[s.rng.Intn(len(s.teams))]
			ownerTeam = team
			b.participants = append(b.participants, teamMembers[team]...)
			createdBy = s.users[b.participants[s.rng.Intn(len(b.participants))]]
			guestCount = s.rng.Intn(4)
		}
		known := map[int]bool{}
		for _, p := range b.participants {
			known[p] = true
		}
		for range guestCount {
			guest := s.rng.Intn(len(s.users))
			if known[guest] {
				continue
			}
			known[guest] = true
			role := "editor"
			if s.rng.Intn(4) == 0 {
				role = "viewer"
			}
			members = append(members, []any{b.id, s.users[guest], role})
			if role == "editor" {
				b.participants = append(b.participants, guest)
			}
		}
		rows = append(rows, []any{b.id, b.title, ownerUser, ownerTeam, createdBy, visibility, created})
		s.boards = append(s.boards, b)
	}
	s.copyRows("boards", []string{"id", "title", "owner_user_id", "owner_team_id", "created_by", "visibility", "created_at"}, rows)
	s.copyRows("board_members", []string{"board_id", "user_id", "role"}, members)
	s.exec(`SELECT claim_board_slug(id, title) FROM boards ORDER BY created_at, id`)
}

func (s *seeder) cardCount() int {
	switch roll := s.rng.Intn(100); {
	case roll < 80:
		return 3 + s.rng.Intn(13)
	case roll < 95:
		return 20 + s.rng.Intn(41)
	default:
		return 150 + s.rng.Intn(251)
	}
}

// seedContent makes lists, labels, cards and what hangs on cards.
func (s *seeder) seedContent() {
	var lists, labels, cards, cardLabels, cardMembers, comments, checklists, items, attachments, activity, watches, stars, visits [][]any
	labelColors := []string{"green", "yellow", "orange", "red", "purple", "blue"}
	for _, b := range s.boards {
		listCount := 3 + s.rng.Intn(3)
		for p := range listCount {
			id := s.newID()
			b.lists = append(b.lists, id)
			lists = append(lists, []any{id, b.id, listTitles[p], float64(p+1) * 1024, p == 4})
		}
		for _, color := range labelColors {
			id := s.newID()
			b.labels = append(b.labels, id)
			labels = append(labels, []any{id, b.id, color, color})
		}
		creator := s.users[b.participants[0]]
		watches = append(watches, []any{creator, "board", b.id})
		for _, p := range b.participants[1:] {
			if s.rng.Intn(3) == 0 {
				watches = append(watches, []any{s.users[p], "board", b.id})
			}
		}
		for n, total := 1, s.cardCount(); n <= total; n++ {
			card := s.newID()
			b.cards = append(b.cards, card)
			list := b.lists[s.rng.Intn(listCount)]
			author := s.users[b.participants[s.rng.Intn(len(b.participants))]]
			created := s.ago(300)
			title := s.sentence(2, 7)
			description := ""
			if s.rng.Intn(2) == 0 {
				description = s.paragraph()
			}
			var due any
			if s.rng.Intn(5) == 0 {
				due = s.base.Add(time.Duration(s.rng.Intn(60)-20) * 24 * time.Hour)
			}
			cards = append(cards, []any{card, list, b.id, n, title, description, float64(n) * 1024, author, created, created, due, s.rng.Intn(100) < 5, []string{}})
			activity = append(activity, []any{b.id, card, author, "card_created", mustJSON(map[string]any{"title": title}), created})
			watches = append(watches, []any{author, "card", card})
			if s.rng.Intn(100) < 40 {
				cardLabels = append(cardLabels, []any{card, b.labels[s.rng.Intn(len(b.labels))]})
			}
			if s.rng.Intn(100) < 30 {
				cardMembers = append(cardMembers, []any{card, s.users[b.participants[s.rng.Intn(len(b.participants))]]})
			}
			for range s.commentCount() {
				commenter := s.users[b.participants[s.rng.Intn(len(b.participants))]]
				at := created.Add(time.Duration(s.rng.Intn(20*24)) * time.Hour)
				comments = append(comments, []any{card, commenter, s.paragraph(), at})
			}
			if s.rng.Intn(100) < 12 {
				for c := range 1 + s.rng.Intn(2) {
					checklist := s.newID()
					checklists = append(checklists, []any{checklist, card, "Checklist " + fmt.Sprint(c+1), float64(c+1) * 1024})
					for it := range 2 + s.rng.Intn(5) {
						items = append(items, []any{checklist, s.sentence(2, 6), s.rng.Intn(2) == 0, float64(it+1) * 1024})
					}
				}
			}
			if s.rng.Intn(100) < 4 {
				key := "seed/" + s.newID()
				attachments = append(attachments, []any{b.id, card, "file-" + fmt.Sprint(n) + ".png", "image/png", int64(20000 + s.rng.Intn(2000000)), key, author, created})
			}
		}
	}
	boardsOfUser := make([][]*board, len(s.users))
	for _, b := range s.boards {
		for _, p := range b.participants {
			boardsOfUser[p] = append(boardsOfUser[p], b)
		}
	}
	for u, own := range boardsOfUser {
		for range min(6, len(own)) {
			b := own[s.rng.Intn(len(own))]
			visits = append(visits, []any{s.users[u], b.id, s.ago(30)})
			if s.rng.Intn(3) == 0 {
				stars = append(stars, []any{b.id, s.users[u]})
			}
		}
	}
	s.copyRows("lists", []string{"id", "board_id", "title", "position", "is_done"}, lists)
	s.copyRows("labels", []string{"id", "board_id", "name", "color"}, labels)
	// link_urls is empty, not NULL: NULL means "not scanned yet" and makes the server backfill every
	// card at start.
	s.copyRows("cards", []string{"id", "list_id", "board_id", "number", "title", "description", "position", "created_by", "created_at", "updated_at", "due_at", "archived", "link_urls"}, cards)
	s.copyRows("card_labels", []string{"card_id", "label_id"}, cardLabels)
	s.copyRows("card_members", []string{"card_id", "user_id"}, uniqueRows(cardMembers, 2))
	s.copyRows("comments", []string{"card_id", "user_id", "body", "created_at"}, comments)
	s.copyRows("checklists", []string{"id", "card_id", "title", "position"}, checklists)
	s.copyRows("checklist_items", []string{"checklist_id", "text", "done", "position"}, items)
	s.copyRows("attachments", []string{"board_id", "card_id", "filename", "content_type", "size_bytes", "storage_key", "uploaded_by", "created_at"}, attachments)
	s.copyRows("activity", []string{"board_id", "card_id", "user_id", "kind", "data", "created_at"}, activity)
	s.copyRows("watches", []string{"user_id", "object_kind", "object_id"}, uniqueRows(watches, 3))
	s.copyRows("board_visits", []string{"user_id", "board_id", "visited_at"}, uniqueRows(visits, 2))
	s.copyRows("board_stars", []string{"board_id", "user_id"}, uniqueRows(stars, 2))
}

func (s *seeder) commentCount() int {
	switch roll := s.rng.Intn(100); {
	case roll < 60:
		return 0
	case roll < 85:
		return 1 + s.rng.Intn(2)
	default:
		return 3 + s.rng.Intn(6)
	}
}

// seedChat gives half of the boards a chat history of up to 80 messages.
func (s *seeder) seedChat() {
	rows, err := s.conn.Query(s.ctx, `SELECT board_id, id FROM chat_channels WHERE kind = 'board'`)
	if err != nil {
		log.Fatal(err)
	}
	channels := map[uuid]uuid{}
	for rows.Next() {
		var board, channel uuid
		if err := rows.Scan(&board, &channel); err != nil {
			log.Fatal(err)
		}
		channels[board] = channel
	}
	rows.Close()
	var messages [][]any
	for _, b := range s.boards {
		if s.rng.Intn(2) == 0 {
			continue
		}
		for range 5 + s.rng.Intn(76) {
			author := s.users[b.participants[s.rng.Intn(len(b.participants))]]
			messages = append(messages, []any{channels[b.id], author, s.sentence(3, 25), s.ago(60)})
		}
	}
	s.copyRows("chat_messages", []string{"channel_id", "user_id", "body", "created_at"}, messages)
}

// seedNotifications gives everyone a feed of the newest activity on the boards they watch.
func (s *seeder) seedNotifications() {
	s.exec(`INSERT INTO notifications (user_id, activity_id, read_at, created_at)
	        SELECT m.id, a.id, CASE WHEN a.id % 3 = 0 THEN a.created_at END, a.created_at
	        FROM users m
	        CROSS JOIN LATERAL (SELECT id, created_at FROM activity
	                            WHERE board_id IN (SELECT object_id FROM watches WHERE user_id = m.id AND object_kind = 'board')
	                            ORDER BY id DESC LIMIT 15) a`)
}

// finish sets what the API keeps in step with the rows, then vacuums and analyzes like the
// autovacuum would have done, so that no maintenance runs during the test.
func (s *seeder) finish() {
	s.exec(`UPDATE boards b SET next_card_number = coalesce((SELECT max(number) FROM cards WHERE board_id = b.id), 0) + 1`)
	s.exec(`VACUUM ANALYZE`)
}

func mustJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		log.Fatal(err)
	}
	return raw
}

// uniqueRows drops the rows whose first keyColumns columns repeat (the join tables have a
// primary key over them).
func uniqueRows(rows [][]any, keyColumns int) [][]any {
	seen := map[string]bool{}
	var unique [][]any
	for _, row := range rows {
		key := fmt.Sprint(row[:keyColumns]...)
		if !seen[key] {
			seen[key] = true
			unique = append(unique, row)
		}
	}
	return unique
}
