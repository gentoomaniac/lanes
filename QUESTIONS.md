# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to "User decisions" in [docs/design.md](docs/design.md).

1. **What may an admin right from an OIDC group do?** (LT-124, question 15 in "Single logout and
   group claims" of docs/design.md.) Default taken, the strict one: a group-given admin runs the
   instance but cannot change sign-in, mail or group mappings, other admins, other people's
   passwords, board ownership or wider visibility, nor shorten the audit log.
