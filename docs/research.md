# Trello: how it looks, behaves and what it offers

Research notes (2026-12-15) used as the reference for this self-hosted clone. Drawn from
general product knowledge plus Atlassian's 2025 "new Trello" announcements
([new trello is here](https://www.atlassian.com/blog/trello/new-trello-is-here),
[support: navigate Trello](https://support.atlassian.com/trello/docs/new-trello-support)).
We borrow the interaction model (boards, lists, cards), not the name, logo or artwork.

## Core model

| Concept | What it is |
|---------|------------|
| Workspace (team) | Group of people that share boards. Has members (admin / normal), a name, a short name, a description and a logo. |
| Board | Canvas of lists. Belongs to a workspace or a single user. Has a title, a background (solid colour, gradient or photo), a star (favourite) per user, members and labels. |
| List (lane) | Vertical column on a board, ordered left to right. Can be renamed, moved, copied, archived. Optional WIP limit (power-up). |
| Card | Item in a list, ordered top to bottom. Its front shows title, labels, cover, badges (due date, checklist progress, comments, attachments, description) and member avatars. |
| Card back (detail) | Modal with title, list name, description (Markdown), labels, members, start/due date with "complete" checkbox, checklists, attachments, cover, custom fields, comments and an activity log. |

## Look

- Top bar: logo, workspace switcher, recent boards, starred boards, templates, "Create" button,
  search, notifications, help, avatar menu (profile, theme, log out).
- Home: boards grouped by workspace as coloured tiles with the background as preview; starred
  and recently viewed boards on top.
- Board view: full-bleed background, a translucent board header (title editable in place,
  star, visibility, member avatars, filter, share button, "..." menu), then lists as
  ~272 px wide rounded grey columns, scrolling horizontally. "Add another list" at the end;
  "Add a card" at the bottom of each list.
- Cards are white rounded rectangles with a subtle shadow; label chips are coloured bars.
- Light and dark theme (follows the OS by default); boards keep their own background.

## Behaviour

- Drag and drop everywhere: cards within and between lists, lists along the board. A
  tilted "ghost" follows the pointer, a placeholder marks the drop spot. Works on touch.
- Inline editing: click a title to edit; Enter saves, Esc cancels. Quick add of cards keeps the
  composer open for the next card.
- Card quick-edit (pencil on hover) for title, labels, members, dates, move, archive.
- Archive instead of delete; archived items can be restored or deleted for good.
- Real-time: changes by others appear live without reload.
- Keyboard shortcuts (e.g. `n` new card, `f` filter, `q` my cards, `/` search, `?` help).
- Filtering a board by keyword, label, member, due date.
- Activity log per board and per card; @mentions in comments notify people.
- Watching a card/list/board sends notifications on changes.

## Sharing and permissions

- Board visibility: Private (board members only), Workspace (all workspace members can see),
  Public (anyone with the link can read).
- Board roles: Admin, Member (normal), Observer (read + comment, paid feature).
- Invite by email or link; workspace admins manage members.

## Beyond the basics (mostly paid tiers)

- Views: Board, Table, Calendar, Timeline, Dashboard, Map; workspace-wide Table and Calendar.
- Templates (board and card templates), Butler automation (rules, buttons, scheduled
  commands), Power-ups (integrations), custom fields, card mirroring, card aging.
- 2025 "new Trello": a personal **Inbox** (capture to-dos, also from email/Slack/Teams) and a
  **Planner** (calendar view connected to Google/Microsoft calendars) shown side by side with a
  board; AI summaries.

## What we take for the first versions

Must-have (MVP): accounts, teams with roles, personal and team boards, visibility, lists and
cards with drag and drop, card details (description, labels, members, due dates, checklists,
comments), archive, board backgrounds, light/dark theme, live updates.

Later: search, filters, activity log, notifications, attachments, templates, table/calendar
views, inbox, automation. See [TASKS.md](../TASKS.md).
