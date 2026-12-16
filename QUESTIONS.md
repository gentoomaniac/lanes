# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to "User decisions" in [docs/design.md](docs/design.md).

1. **OIDC: link existing accounts by email only after a password login?** (2026-12-16, also a
   card in Decisions on the Lanes board.) Silent linking by email lets someone who registered
   your address first keep a way into your account. Default taken: a new SSO user with a
   verified email gets an account; an existing account with a password is linked only from the
   profile after signing in with it (`link_required` on the login page); accounts made by SSO
   are matched by issuer and subject. Alternative: keep silent linking and wipe the old
   password, sessions and tokens when linking.
