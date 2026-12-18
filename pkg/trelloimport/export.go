// Package trelloimport turns a Trello board JSON export (Board menu, Print, export and share,
// Export as JSON) into a Lanes board. Parse reads the export, BuildPlan maps it to what Lanes
// stores, Import writes the plan in one transaction. See docs/design.md, "Trello import".
package trelloimport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// MaxExportBytes is the largest export accepted. It is the same limit the attachments will use
// for uploads (docs/design.md, "Attachments"); a board with years of history is a few MB.
const MaxExportBytes = 25 << 20

// Export is the part of Trello's board export that Lanes reads; everything else is ignored.
type Export struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Prefs struct {
		BackgroundColor string `json:"backgroundColor"`
		BackgroundImage string `json:"backgroundImage"`
		// BackgroundImageScaled lists the photo in several sizes.
		BackgroundImageScaled []ScaledImage `json:"backgroundImageScaled"`
		BackgroundTopColor    string        `json:"backgroundTopColor"`
		PermissionLevel       string        `json:"permissionLevel"`
		// CardCovers is Trello's board switch for card covers; absent in older exports, which show them.
		CardCovers *bool `json:"cardCovers"`
	} `json:"prefs"`
	Labels     []Label     `json:"labels"`
	Lists      []List      `json:"lists"`
	Cards      []Card      `json:"cards"`
	Checklists []Checklist `json:"checklists"`
	Members    []Member    `json:"members"`
	Actions    []Action    `json:"actions"`
}

// ScaledImage is one size of a photo.
type ScaledImage struct {
	Width int    `json:"width"`
	URL   string `json:"url"`
}

type Label struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type List struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Closed bool    `json:"closed"`
	Pos    float64 `json:"pos"`
}

type Card struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Desc        string     `json:"desc"`
	Closed      bool       `json:"closed"`
	Pos         float64    `json:"pos"`
	IDList      string     `json:"idList"`
	Due         *time.Time `json:"due"`
	Start       *time.Time `json:"start"`
	DueComplete bool       `json:"dueComplete"`
	IDLabels    []string   `json:"idLabels"`
	IDMembers   []string   `json:"idMembers"`
	ShortLink   string     `json:"shortLink"`
	// IDShort is the card's number on its Trello board; 0 when an export lacks it.
	IDShort int `json:"idShort"`
	Cover   struct {
		Color string `json:"color"`
	} `json:"cover"`
	Attachments []Attachment `json:"attachments"`
}

type Attachment struct {
	ID       string `json:"id"`
	Bytes    int64  `json:"bytes"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	IsUpload bool   `json:"isUpload"`
}

type Checklist struct {
	ID         string          `json:"id"`
	IDCard     string          `json:"idCard"`
	Name       string          `json:"name"`
	Pos        float64         `json:"pos"`
	CheckItems []ChecklistItem `json:"checkItems"`
}

type ChecklistItem struct {
	Name  string  `json:"name"`
	Pos   float64 `json:"pos"`
	State string  `json:"state"`
}

type Member struct {
	ID       string `json:"id"`
	FullName string `json:"fullName"`
	Username string `json:"username"`
}

// Action is an entry of the board's history; only commentCard actions are used.
type Action struct {
	ID            string    `json:"id"`
	Type          string    `json:"type"`
	Date          time.Time `json:"date"`
	MemberCreator Member    `json:"memberCreator"`
	Data          struct {
		Text string `json:"text"`
		Card struct {
			ID string `json:"id"`
		} `json:"card"`
	} `json:"data"`
}

// Item budgets. The byte limit alone does not bound memory: every `null` or `{}` is a few bytes
// in the file and a whole struct once decoded. The top-level collections are counted while they
// are decoded (decodeItems); everything nested in their items (attachments, check items, id
// lists) is counted in a pass over the tokens before anything is decoded (checkNestedBudget).
const (
	maxLabels     = 1_000
	maxLists      = 1_000
	maxMembers    = 1_000
	maxCards      = 20_000
	maxChecklists = 20_000
	maxActions    = 100_000

	// Array elements nested in the items of the collections, by the key of the array. Sized for
	// real boards, an order of magnitude above the largest ones seen.
	maxCheckItems  = 50_000
	maxAttachments = 20_000
	maxCardIDs     = 100_000 // idLabels, and idMembers, each in total
	maxOtherNested = 200_000 // every other nested array, in total

	// maxStringBytes is the longest single JSON string accepted; descriptions are cut to far less.
	maxStringBytes = 1 << 20
)

// Parse reads an export of at most MaxExportBytes and checks that it looks like a board and
// stays within the item budgets.
func Parse(r io.Reader) (*Export, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxExportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxExportBytes {
		return nil, fmt.Errorf("export is larger than %d MB", MaxExportBytes>>20)
	}
	err = checkNestedBudget(data)
	var export *Export
	if err == nil {
		export, err = decodeExport(json.NewDecoder(bytes.NewReader(data)))
	}
	if err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errors.New("not a JSON file")
		}
		return nil, err
	}
	return export, validate(export)
}

// decodeExport walks the top-level object so that the big collections can be counted while they
// are decoded. Keys Lanes does not read are skipped.
func decodeExport(dec *json.Decoder) (*Export, error) {
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		if err == nil {
			err = errors.New("not a Trello board export: expected a JSON object")
		}
		return nil, err
	}
	var export Export
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch token.(string) {
		case "id":
			err = dec.Decode(&export.ID)
		case "name":
			err = dec.Decode(&export.Name)
		case "prefs":
			err = dec.Decode(&export.Prefs)
		case "labels":
			export.Labels, err = decodeItems[Label](dec, "labels", maxLabels)
		case "lists":
			export.Lists, err = decodeItems[List](dec, "lists", maxLists)
		case "cards":
			export.Cards, err = decodeItems[Card](dec, "cards", maxCards)
		case "checklists":
			export.Checklists, err = decodeItems[Checklist](dec, "checklists", maxChecklists)
		case "members":
			export.Members, err = decodeItems[Member](dec, "members", maxMembers)
		case "actions":
			export.Actions, err = decodeItems[Action](dec, "actions", maxActions)
		default:
			var skipped json.RawMessage
			err = dec.Decode(&skipped)
		}
		if err != nil {
			return nil, fmt.Errorf("not a Trello board export: %w", err)
		}
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("not a Trello board export: unexpected data after the board")
	}
	return &export, nil
}

// nestedLimits are the budgets of arrays nested in collection items, by the key of the array;
// arrays under other keys share maxOtherNested. encoding/json matches field names with Unicode
// case folding ("CHECKITEMS", "checkItemſ" are decoded as checkItems), so the keys are compared
// with strings.EqualFold.
var nestedLimits = []struct {
	key   string
	limit int
}{
	{"checkItems", maxCheckItems},
	{"attachments", maxAttachments},
	{"idLabels", maxCardIDs},
	{"idMembers", maxCardIDs},
}

// nestedBudget returns the budget an array under the given key counts against.
func nestedBudget(key string) (name string, limit int) {
	for _, budget := range nestedLimits {
		if strings.EqualFold(key, budget.key) {
			return budget.key, budget.limit
		}
	}
	return "other", maxOtherNested
}

// checkNestedBudget walks the tokens of the whole document before anything is decoded. It
// counts the elements of arrays that sit inside an item of a top-level collection (millions of
// `{}` in a card's attachments are rejected after a few MB, not after allocating them all) and
// rejects single strings over maxStringBytes.
func checkNestedBudget(data []byte) error {
	const nestedDepth = 4 // document object, collection array, item object, nested array

	type container struct {
		delim      json.Delim
		key        string // the key this container is the value of, if its parent is an object
		pendingKey string // in an object: the key whose value comes next
		wantsKey   bool   // in an object: the next token is a key
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var open []container
	counted := map[string]int{}
	for {
		token, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if text, isString := token.(string); isString && len(text) > maxStringBytes {
			return fmt.Errorf("the export has a text longer than %d bytes", maxStringBytes)
		}
		delim, isDelim := token.(json.Delim)
		if isDelim && (delim == '}' || delim == ']') {
			open = open[:len(open)-1]
			if len(open) > 0 && open[len(open)-1].delim == '{' {
				open[len(open)-1].wantsKey = true
			}
			continue
		}

		var parent *container
		if len(open) > 0 {
			parent = &open[len(open)-1]
		}
		if parent != nil && parent.delim == '{' && parent.wantsKey {
			parent.pendingKey, parent.wantsKey = token.(string), false
			continue
		}
		if parent != nil && parent.delim == '[' && len(open) >= nestedDepth {
			budget, limit := nestedBudget(parent.key)
			if counted[budget]++; counted[budget] > limit {
				return fmt.Errorf("the export has more than %d entries in its %q lists", limit, budget)
			}
		}
		switch {
		case isDelim:
			next := container{delim: delim, wantsKey: delim == '{'}
			if parent != nil && parent.delim == '{' {
				next.key = parent.pendingKey
			}
			open = append(open, next)
		case parent != nil && parent.delim == '{':
			parent.wantsKey = true
		}
	}
}

// decodeItems reads a JSON array of objects, dropping nulls, and fails as soon as it holds more
// than limit entries (nulls count) instead of after decoding all of them.
func decodeItems[T any](dec *json.Decoder, what string, limit int) ([]T, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if token == nil {
		return nil, nil
	}
	if token != json.Delim('[') {
		return nil, fmt.Errorf("%s must be a list", what)
	}
	var items []T
	for seen := 1; dec.More(); seen++ {
		if seen > limit {
			return nil, fmt.Errorf("the export has more than %d %s", limit, what)
		}
		var item *T
		if err := dec.Decode(&item); err != nil {
			return nil, err
		}
		if item != nil {
			items = append(items, *item)
		}
	}
	_, err = dec.Token() // the closing bracket
	return items, err
}

// trelloID is the form of Trello's object ids (MongoDB ObjectIds).
var trelloID = regexp.MustCompile(`^[0-9a-f]{24}$`)

func validate(export *Export) error {
	if strings.TrimSpace(export.Name) == "" {
		return errors.New("not a Trello board export: the board has no name")
	}
	for _, member := range export.Members {
		if !trelloID.MatchString(member.ID) {
			return fmt.Errorf("member id %q is not a Trello id", clip(member.ID, 40))
		}
	}
	for _, list := range export.Lists {
		if strings.TrimSpace(list.Name) == "" {
			return fmt.Errorf("list %q has no name", list.ID)
		}
	}
	for _, card := range export.Cards {
		if strings.TrimSpace(card.Name) == "" {
			return fmt.Errorf("card %q has no name", card.ID)
		}
	}
	return errors.Join(
		checkUniqueIDs("label", export.Labels, func(l Label) string { return l.ID }),
		checkUniqueIDs("list", export.Lists, func(l List) string { return l.ID }),
		checkUniqueIDs("card", export.Cards, func(c Card) string { return c.ID }),
		checkUniqueIDs("checklist", export.Checklists, func(c Checklist) string { return c.ID }),
		checkUniqueIDs("member", export.Members, func(m Member) string { return m.ID }),
	)
}

// checkUniqueIDs rejects two items with the same id, which would make references ambiguous.
func checkUniqueIDs[T any](what string, items []T, idOf func(T) string) error {
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		id := idOf(item)
		if id != "" && seen[id] {
			return fmt.Errorf("two %ss have the id %q", what, id)
		}
		seen[id] = true
	}
	return nil
}
