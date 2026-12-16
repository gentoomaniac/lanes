# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to "User decisions" in [docs/design.md](docs/design.md).

## Password reset: also unlink external logins and end personal bot tokens? (2026-12-16)

An audit found that someone could register your email first (Lanes doesn't verify it), link their
own Google/GitHub account and keep signing in through it after you reset the password by mail.

**Default taken:** a reset through the mailed link (which proves the mailbox) also unlinks every
external login of the account, revokes its personal bots' API tokens and the invite links it
created (sessions and own API tokens were already revoked). The reset page and mail say so; you
link your providers again in the profile. Alternatives: unlink only providers whose email differs,
or verify emails at registration. Decisions card on the Lanes Tasks board.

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
