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
