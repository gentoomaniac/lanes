# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to "User decisions" in [docs/design.md](docs/design.md).

1. **Instance admins and board content.** The admin boards panel manages boards (archive,
   delete, visibility, move, transfer) without showing their cards; reading content means adding
   yourself as a member, which is logged. Or should instance admins read every board directly?
2. **Team admins and private team boards.** Team owners/admins become board admin on all of the
   team's boards, including boards a few members made private inside the team. Or should
   private team boards stay out of reach of team admins (they would only see that they exist)?
