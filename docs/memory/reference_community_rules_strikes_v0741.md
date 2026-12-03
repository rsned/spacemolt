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
