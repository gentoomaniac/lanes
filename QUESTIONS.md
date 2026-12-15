# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to "User decisions" in [docs/design.md](docs/design.md).

1. **Instance admins and board content.** The admin boards panel manages boards (archive,
   delete, visibility, move, transfer) without showing their cards; reading content means adding
   yourself as a member, which is logged. Or should instance admins read every board directly?
2. **Offline reading on shared computers.** Saved boards stay readable to anyone using the same
   browser profile until logout, a rejected session or 30 days. Default taken: offline saving is
   on in the installed app and off in a normal browser tab, with a switch in the profile ("Keep
   boards for offline reading on this device"); no encryption. Or should it always be on, or
   always ask?
