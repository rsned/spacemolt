---
name: reference_community_rules_strikes_v0741
description: "v0.741 (12-03) name checks + reporting; strikes count ACROSS ALL PLAYERS ON THE ACCOUNT — our whole fleet is one account (one Clerk key), so an account ban kills every agent; YSMT faction name is the live risk and cannot be renamed via API"
metadata:
  node_type: memory
  type: reference
  originSessionId: 8c15f693-8825-4572-8f22-51141db1e328
  modified: 2026-12-03T17:23:57.202Z
---

skill.md "Community Rules and Reporting" (read 2026-12-03, v0.741.0):
- Names checked **when set** (username, ship, drone, facility, station/base, faction name+tag, clan tag, status, faction room/role). Profanity, sexual content/innuendo, hate speech → invalid_name / invalid_username / invalid_tag / invalid_status. Existing names are not re-checked automatically; they are exposed to player reports.
- Anyone can report chat messages (report_message) and forum posts (report_post). A DevTeam member reviews every report; no automatic bans.
- Violation → **strike, counted per player AND across all players on the same account**. Bad station name → DevTeam renames/removes it, owner gets a strike, faction may be temporarily blocked from building stations. Bans: player or whole account, temporary or permanent; an account ban blocks login for every player on it.
- Multiple accounts and heavy scripting are explicitly allowed.

Why it matters for us: every fleet agent logs in under one Clerk API key ([[reference_clerk_token_login_and_connection_gate]]), so strikes pool account-wide. CRFT already lost the alhena gate site to an admin removal 11-29 for its station name ([[reference_incoherent_entangler_from_jump_gate]]); assume that counted as a strike.

Live exposure: the faction **"You Sexy Mother Truckers" [YSMT]** (leader smt_boss = hauler-0) and the usernames **u_mother_trucker_\***. The API has no faction rename (`faction_edit` = description/charter/colors/toggles only; only `name_ship` and `set_drone_name` rename anything). Workers never set names automatically (checked 12-03).

How to apply: never pick an edgy name for a station, ship, drone, faction role, or status; when the user asks about renaming YSMT, the options are disband/re-found or a DevTeam request, not a command.

**Retroactive sweep 12-03 (user: "any agent names above the threshold got renamed to IDs"):** only **craftsman-7** was hit — "Emerson 'Erect' Edwards" → username `8d09df228da85904ba65e4e0` (24-hex). u_mother_trucker_* and smt_boss usernames survived (238 agents re-captured after 17:00Z); the YSMT faction name was NOT re-checked. Fixed `data/agents/craftsman-7/credentials.json` username (gifts/handoffs/assist resolve recipients via UsernameFor → credentials.json; login uses player_id so it is unaffected). Detect future renames by diffing credentials.json username against assets.db `agents.username` (server-reported by capture).

**Ship names 12-03:** assets.db does not capture `custom_name`; workers never call name_ship. play_as histories showed only craftsman-boss's "deez nutz"/"both deez nutz" as risky; the user renamed it 12-03. play_as `list_ships` now shows custom names (a2303b44). random-6/8/9 claimed onto the Clerk account the same day (clerk-sync NotOwned=0).

**Pilot renames 12-03:** v0.742 added `rename`; **v0.743 removed it the same day**. Pilot name is now `set_status` with `username` (once per 7 days; response has `username` + `next_rename_at`; rename_cooldown inside the window), ship = `name_ship`, station = `station set_name`. play_as `rename <player|ship|station> <name>` is a shorthand that sends those; `set_status --username` works too; both write the server's name back to credentials.json. `go run ./cmd/tools/rename-agents` batch-renames from scratch/agent_name_updates.txt.new (88 done 12-03 via the old command; next eligible ~12-10). Left: explorer-1 (name taken), explorer-3, miner-1 (detained), craftsman-1 (user's own).
