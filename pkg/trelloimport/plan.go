package trelloimport

import (
	"cmp"
	"crypto/rand"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gentoomaniac/lanes/pkg/budgets"
)

// positionStep is the spacing Lanes uses between siblings (pkg/api/position.go).
const positionStep = 1024.0

// Text limits, so that an export cannot make the plan (and the database) much larger than the
// export itself. Titles and descriptions are cut, not rejected: the rest of the board is still
// worth importing.
const (
	maxNameBytes        = 512      // titles of lists, cards, labels, checklists and items
	maxLinkLabelBytes   = 100      // the card title shown in a rewritten link
	maxURLBytes         = 2048     // attachment addresses
	maxDescriptionBytes = 64 << 10 // descriptions with their attachment list, and comments
)

// exportedActionLimit is how many actions Trello puts into an export; a board that reaches it
// has probably lost its oldest comments.
const exportedActionLimit = 1000

// Plan is everything Import writes. Ids are chosen here, so that links between imported cards
// can be written into the descriptions before anything is stored.
type Plan struct {
	BoardID string
	// TrelloID and the TrelloIDs of the parts below tie the Lanes objects to their Trello origin
	// (table trello_objects), so that a board is recognised as imported already.
	TrelloID   string
	Title      string
	Background string
	// ShowCovers is Trello's "card covers" board preference.
	ShowCovers bool
	// BackgroundPhoto is the stored photo that becomes the board's background, replacing
	// Background (the fallback).
	BackgroundPhoto *StoredFile
	// BoardMemberIDs are the mapped Lanes users to add as board members (not the importer).
	BoardMemberIDs []string
	Labels         []PlannedLabel
	Lists          []*PlannedList
	Warnings       []string
}

type PlannedLabel struct {
	TrelloID string
	ID       string
	Name     string
	Color    string
}

type PlannedList struct {
	TrelloID string
	Title    string
	Position float64
	Archived bool
	Cards    []*PlannedCard
}

type PlannedCard struct {
	TrelloID    string
	ID          string
	Number      int
	Title       string
	Description string
	Position    float64
	Archived    bool
	Start, Due  *time.Time
	DueComplete bool
	CoverColor  *string
	LabelIDs    []string
	MemberIDs   []string
	Checklists  []PlannedChecklist
	Comments    []PlannedComment
	Files       []StoredFile
}

// StoredFile is an attachment whose content is in the file store already; Import records it.
type StoredFile struct {
	Name        string
	ContentType string
	StorageKey  string
	Size        int64
}

type PlannedChecklist struct {
	TrelloID string
	Title    string
	Position float64
	Items    []PlannedItem
}

type PlannedItem struct {
	Text     string
	Done     bool
	Position float64
}

type PlannedComment struct {
	TrelloID  string
	UserID    string
	Body      string
	CreatedAt time.Time
}

// numberCards gives each card its Trello number (idShort), which is free on the new board. A card
// without one, or one that repeats another's, is numbered in the export's order above the largest
// number kept.
func numberCards(exported []Card, planned map[string]*PlannedCard) {
	taken := make(map[int]bool)
	largest := 0
	for _, card := range exported {
		if p, isKept := planned[card.ID]; isKept && card.IDShort > 0 && !taken[card.IDShort] {
			p.Number = card.IDShort
			taken[card.IDShort] = true
			largest = max(largest, card.IDShort)
		}
	}
	for _, card := range exported {
		if p, isKept := planned[card.ID]; isKept && p.Number == 0 {
			largest++
			p.Number = largest
		}
	}
}

// Summary counts what a plan contains, for the preview.
type Summary struct {
	Lists          int `json:"lists"`
	Cards          int `json:"cards"`
	ArchivedCards  int `json:"archived_cards"`
	Labels         int `json:"labels"`
	Checklists     int `json:"checklists"`
	ChecklistItems int `json:"checklist_items"`
	Comments       int `json:"comments"`
}

func (p *Plan) Summary() Summary {
	s := Summary{Lists: len(p.Lists), Labels: len(p.Labels)}
	for _, list := range p.Lists {
		for _, card := range list.Cards {
			s.Cards++
			if card.Archived {
				s.ArchivedCards++
			}
			s.Checklists += len(card.Checklists)
			for _, checklist := range card.Checklists {
				s.ChecklistItems += len(checklist.Items)
			}
			s.Comments += len(card.Comments)
		}
	}
	return s
}

// BuildPlan maps the export to Lanes. memberMapping maps Trello member ids to Lanes user ids;
// members that are absent or mapped to "" are skipped. Comments of skipped members are kept
// under importerID with an "Originally by" line.
func BuildPlan(export *Export, memberMapping map[string]string, importerID string) *Plan {
	return BuildPlanWithFiles(export, memberMapping, importerID, nil)
}

// BackgroundFileKey is the key of the board's photo background in the files of
// BuildPlanWithFiles; Trello's attachment ids are 24 hex digits, so it cannot clash.
const BackgroundFileKey = "background"

// BuildPlanWithFiles is BuildPlan for files that are stored already: files maps the Trello
// attachment id to the stored file, and BackgroundFileKey to the board's photo. Files of
// attachments become attachments of their card instead of lines in its description.
func BuildPlanWithFiles(export *Export, memberMapping map[string]string, importerID string, files map[string]StoredFile) *Plan {
	budget := budgets.Default()
	plan := &Plan{BoardID: newUUID(), TrelloID: export.ID, Title: clip(strings.TrimSpace(export.Name), maxNameBytes)}
	warn := func(format string, args ...any) { plan.Warnings = append(plan.Warnings, fmt.Sprintf(format, args...)) }

	plan.Background = mapBackground(export)
	plan.ShowCovers = export.Prefs.CardCovers == nil || *export.Prefs.CardCovers
	if photo, isStored := files[BackgroundFileKey]; isStored {
		plan.BackgroundPhoto = &photo
	}
	if len(export.Actions) >= exportedActionLimit {
		warn("The export holds %d actions, the most Trello includes: older comments may be missing.", len(export.Actions))
	}

	labelIDs := make(map[string]string, len(export.Labels))
	for _, trelloLabel := range export.Labels {
		color, isKnown := mapColor(trelloLabel.Color)
		if !isKnown {
			warn("Label %q has the colour %q, which Lanes does not have; it is gray.", clip(trelloLabel.Name, maxLinkLabelBytes), clip(trelloLabel.Color, maxLinkLabelBytes))
		}
		label := PlannedLabel{ID: newUUID(), TrelloID: trelloLabel.ID, Name: clip(trelloLabel.Name, maxNameBytes), Color: color}
		labelIDs[trelloLabel.ID] = label.ID
		plan.Labels = append(plan.Labels, label)
	}

	lanesUserOf := func(trelloMemberID string) string { return memberMapping[trelloMemberID] }
	for _, member := range export.Members {
		userID := lanesUserOf(member.ID)
		if userID != "" && userID != importerID && !slices.Contains(plan.BoardMemberIDs, userID) {
			plan.BoardMemberIDs = append(plan.BoardMemberIDs, userID)
		}
	}

	cardsByTrelloID := make(map[string]*PlannedCard)
	listsByTrelloID := make(map[string]*PlannedList)
	for _, list := range sortedByPosition(export.Lists, func(l List) float64 { return l.Pos }) {
		planned := &PlannedList{TrelloID: list.ID, Title: clip(strings.TrimSpace(list.Name), maxNameBytes), Position: float64(len(plan.Lists)+1) * positionStep, Archived: list.Closed}
		plan.Lists = append(plan.Lists, planned)
		listsByTrelloID[list.ID] = planned
	}

	// Card ids come first because descriptions link to other cards.
	// Cards over the budget of open cards are left out; Trello itself allows no more per board.
	cardIDs := make(map[string]string, len(export.Cards))
	linkTargets := make(map[string]linkTarget)
	openCards, skippedCards, droppedAssignments := 0, 0, 0
	for _, card := range export.Cards {
		list, ok := listsByTrelloID[card.IDList]
		if !ok {
			continue
		}
		if !card.Closed && !list.Archived {
			if openCards == budget.OpenCardsPerBoard {
				skippedCards++
				continue
			}
			openCards++
		}
		cardIDs[card.ID] = newUUID()
		if card.ShortLink != "" {
			linkTargets[card.ShortLink] = linkTarget{id: cardIDs[card.ID], title: clip(strings.TrimSpace(card.Name), maxLinkLabelBytes)}
		}
	}

	fileCount := 0
	for _, card := range sortedByPosition(export.Cards, func(c Card) float64 { return c.Pos }) {
		list, hasList := listsByTrelloID[card.IDList]
		if !hasList {
			warn("Card %q is in a list that is not in the export and is skipped.", clip(card.Name, maxLinkLabelBytes))
			continue
		}
		cardID, isKept := cardIDs[card.ID]
		if !isKept {
			continue
		}
		planned := &PlannedCard{
			TrelloID:    card.ID,
			ID:          cardID,
			Title:       clip(strings.TrimSpace(card.Name), maxNameBytes),
			Position:    float64(len(list.Cards)+1) * positionStep,
			Archived:    card.Closed,
			Start:       card.Start,
			Due:         card.Due,
			DueComplete: card.DueComplete,
		}
		description, notDownloaded := describe(card, files)
		fileCount += notDownloaded
		planned.Description = clip(rewriteCardLinks(description, plan.BoardID, linkTargets), maxDescriptionBytes)
		if card.Cover.Color != "" {
			color, _ := mapColor(card.Cover.Color)
			planned.CoverColor = &color
		}
		for _, trelloLabelID := range card.IDLabels {
			if id, ok := labelIDs[trelloLabelID]; ok {
				if len(planned.LabelIDs) == budget.LabelsPerCard {
					droppedAssignments++
					continue
				}
				planned.LabelIDs = append(planned.LabelIDs, id)
			}
		}
		for _, trelloMemberID := range card.IDMembers {
			if userID := lanesUserOf(trelloMemberID); userID != "" && !slices.Contains(planned.MemberIDs, userID) {
				if len(planned.MemberIDs) == budget.MembersPerCard {
					droppedAssignments++
					continue
				}
				planned.MemberIDs = append(planned.MemberIDs, userID)
			}
		}
		list.Cards = append(list.Cards, planned)
		for _, attachment := range card.Attachments {
			if file, isStored := files[attachment.ID]; isStored {
				planned.Files = append(planned.Files, file)
			}
		}
		cardsByTrelloID[card.ID] = planned
	}
	numberCards(export.Cards, cardsByTrelloID)
	if droppedAssignments > 0 {
		warn("%d label and member assignments are skipped: a card has at most %d labels and %d members.",
			droppedAssignments, budget.LabelsPerCard, budget.MembersPerCard)
	}
	if skippedCards > 0 {
		warn("%d cards are skipped: a board shows at most %d open cards.", skippedCards, budget.OpenCardsPerBoard)
	}
	if fileCount > 0 {
		warn("%d file attachments are listed in the card descriptions but not downloaded.", fileCount)
	}

	itemsOfCard := make(map[*PlannedCard]int)
	droppedChecklists, droppedItems := 0, 0
	for _, checklist := range sortedByPosition(export.Checklists, func(c Checklist) float64 { return c.Pos }) {
		card, ok := cardsByTrelloID[checklist.IDCard]
		if !ok {
			continue
		}
		if len(card.Checklists) == budget.ChecklistsPerCard {
			droppedChecklists++
			continue
		}
		planned := PlannedChecklist{TrelloID: checklist.ID, Title: clip(strings.TrimSpace(checklist.Name), maxNameBytes), Position: float64(len(card.Checklists)+1) * positionStep}
		for _, item := range sortedByPosition(checklist.CheckItems, func(i ChecklistItem) float64 { return i.Pos }) {
			if itemsOfCard[card] == budget.ChecklistItemsPerCard {
				droppedItems++
				continue
			}
			itemsOfCard[card]++
			planned.Items = append(planned.Items, PlannedItem{
				Text: clip(strings.TrimSpace(item.Name), maxNameBytes), Done: item.State == "complete", Position: float64(len(planned.Items)+1) * positionStep,
			})
		}
		card.Checklists = append(card.Checklists, planned)
	}

	if droppedChecklists > 0 || droppedItems > 0 {
		warn("%d checklists and %d checklist items are skipped: a card has at most %d checklists and %d items.",
			droppedChecklists, droppedItems, budget.ChecklistsPerCard, budget.ChecklistItemsPerCard)
	}

	for _, action := range sortedByDate(export.Actions) {
		card, ok := cardsByTrelloID[action.Data.Card.ID]
		if action.Type != "commentCard" || !ok || strings.TrimSpace(action.Data.Text) == "" {
			continue
		}
		comment := PlannedComment{TrelloID: action.ID, UserID: lanesUserOf(action.MemberCreator.ID), CreatedAt: action.Date}
		body := clip(action.Data.Text, maxDescriptionBytes)
		if comment.UserID == "" {
			comment.UserID = importerID
			body = clip("*Originally by "+authorName(action.MemberCreator)+"*\n\n"+body, maxDescriptionBytes)
		}
		comment.Body = body
		card.Comments = append(card.Comments, comment)
	}
	return plan
}

func authorName(member Member) string {
	switch {
	case member.FullName != "":
		return clip(member.FullName, maxNameBytes)
	case member.Username != "":
		return clip(member.Username, maxNameBytes)
	default:
		return "an unknown Trello user"
	}
}

// describe returns the card description with its attachments listed below, cut to
// maxDescriptionBytes. Attachments whose file is stored (by Trello id) are not listed: they
// become attachments of the card. Other files stay links that need a Trello login; the second
// result counts them. Only http and https addresses are linked.
func describe(card Card, stored map[string]StoredFile) (description string, fileCount int) {
	description = clip(strings.TrimSpace(card.Desc), maxDescriptionBytes)
	listed := slices.DeleteFunc(slices.Clone(card.Attachments), func(a Attachment) bool {
		_, isStored := stored[a.ID]
		return isStored
	})
	if len(listed) == 0 {
		return description, 0
	}
	var section strings.Builder
	section.WriteString("## Trello attachments\n")
	for _, attachment := range listed {
		if section.Len() >= maxDescriptionBytes {
			break
		}
		address := clip(attachment.URL, maxURLBytes)
		name := bracketsEscaped.Replace(clip(cmp.Or(attachment.Name, address), maxNameBytes))
		if isWebAddress(address) {
			fmt.Fprintf(&section, "- [%s](%s)", name, address)
		} else {
			fmt.Fprintf(&section, "- %s (address not linked)", name)
		}
		if attachment.IsUpload {
			section.WriteString(" (file, needs a Trello login)")
			fileCount++
		}
		section.WriteString("\n")
	}
	if description == "" {
		return strings.TrimSpace(section.String()), fileCount
	}
	return description + "\n\n" + strings.TrimSpace(section.String()), fileCount
}

func isWebAddress(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" && !strings.ContainsAny(address, " ()<>")
}

// clip cuts text to at most maxBytes, at a character boundary.
func clip(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

var bracketsEscaped = strings.NewReplacer("[", `\[`, "]", `\]`)

// trelloCardURL matches card links such as https://trello.com/c/Xy9Zk2/12-pick-a-cms.
var trelloCardURL = regexp.MustCompile(`https?://trello\.com/c/([A-Za-z0-9]+)(?:/[^\s)\]>]*)?`)

// linkTarget is an imported card that links to its Trello URL can point at.
type linkTarget struct{ id, title string }

// rewriteCardLinks points links to cards of the export at the imported cards. A bare URL
// becomes a Markdown link titled with the card, so that it stays clickable; one that already is
// a link target keeps its surroundings.
func rewriteCardLinks(text, boardID string, targets map[string]linkTarget) string {
	var rewritten strings.Builder
	copiedUpTo := 0
	for _, match := range trelloCardURL.FindAllStringSubmatchIndex(text, -1) {
		if rewritten.Len() > maxDescriptionBytes {
			break // the caller cuts the text there anyway
		}
		urlStart, urlEnd := match[0], match[1]
		target, ok := targets[text[match[2]:match[3]]]
		if !ok {
			continue
		}
		replacement := "/b/" + boardID + "/c/" + target.id
		isLinkTarget := urlStart > 0 && (text[urlStart-1] == '(' || text[urlStart-1] == '<')
		if !isLinkTarget {
			replacement = "[" + bracketsEscaped.Replace(target.title) + "](" + replacement + ")"
		}
		rewritten.WriteString(text[copiedUpTo:urlStart])
		rewritten.WriteString(replacement)
		copiedUpTo = urlEnd
	}
	rewritten.WriteString(text[copiedUpTo:])
	return rewritten.String()
}

// sortedByPosition returns a copy ordered by Trello's pos; equal positions keep the export order.
func sortedByPosition[T any](items []T, position func(T) float64) []T {
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b T) int {
		switch {
		case position(a) < position(b):
			return -1
		case position(a) > position(b):
			return 1
		}
		return 0
	})
	return sorted
}

func sortedByDate(actions []Action) []Action {
	sorted := slices.Clone(actions)
	slices.SortStableFunc(sorted, func(a, b Action) int { return a.Date.Compare(b.Date) })
	return sorted
}

// newUUID returns a random (version 4) UUID.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
