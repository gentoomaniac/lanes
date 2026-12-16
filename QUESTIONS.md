# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to "User decisions" in [docs/design.md](docs/design.md).

## oxlint instead of ESLint (2026-12-16)

The code-quality review asked for ESLint with the React hooks rules. typescript-eslint does not
support TypeScript 7 yet (the web app uses it), so ESLint cannot parse the code.

**Default taken:** oxlint (`web/.oxlintrc.json`) with the correctness rules and the React hooks
rules, in `make check` and the CI `web` job; TypeScript 7 stays. The four React Compiler rules
(setting state in effects, refs during render, purity, useMemo form) are off: their 44 findings
are refactoring work, not bugs. Alternatives: go back to TypeScript 6 and use ESLint, or switch
to ESLint once typescript-eslint supports TypeScript 7.

## Defaults for chat files, typing indicators and templates (2026-12-16)

Taken so the work can go on; say if you want any of them different.

- **Chat files:** files and pasted images in messages work like comment files: draft upload,
  owned by the message once sent, count against the uploader's storage limit, download only for
  people who can read the channel, deleted with the message. At most 10 files per message.
- **Typing indicators:** no storage; at most one event per person and channel every ~3 s,
  shown as "Name is typing…" for ~6 s.
- **Board templates:** a board marked as template is copied with its lists, labels and cards
  (descriptions, checklists unchecked, labels), not members, comments, attachments, due dates
  or chat; the new board gets the default visibility.
- **Card templates:** "From template…" in a list copies title, description, checklists and
  labels from a template card of the same board.
