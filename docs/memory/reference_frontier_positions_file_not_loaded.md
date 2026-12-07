---
name: reference_frontier_positions_file_not_loaded
description: "kb/data/frontier_positions.json (operator's screenshot-fitted frontier coordinates) is read only by the kb site generators, never by the client KB; unmeasured frontier systems sat at (0,0) until 22 were loaded by hand 12-05"
metadata:
  node_type: memory
  type: reference
  originSessionId: 01717b0d-a100-4320-9393-83b1a4fc69ea
  modified: 2026-12-07T20:45:12.878Z
---

The API gives frontier systems no coordinates (0,0 placeholder). The client KB (`systems.position_x/y`,
`position_source` api|estimate|measured) gets a frontier position only from a pathfinder drift measurement
(`RecordMeasuredSystemPosition`) or the migration-75 estimates. The operator's saved offline copy,
`~/spacemolt/kb/data/frontier_positions.json` (also `learned_positions.json`), is read only by the kb repo
(`internal/frontier`, generate-galaxy-map, snapshot-positions).

**2026-12-05:** 22 systems (incl. Rending Core, a severity-4 hazard) were at (0,0). Nothing had overwritten
them: both upserts already refuse (0,0) (commits 22791b88, 27fc0d09). They were simply never measured and the
file was never loaded. Loaded them as `position_source='estimate'` (a later measurement still replaces them).
Measured positions agree with the screenshot fits to within ~100 GU (the drift capture radius).

**How to apply:** only Sol may sit at (0,0) (operator rule). Newly fitted systems need loading by hand
until an import step exists. Geometry over the KB must skip (0,0) rows other than Sol.
Side effect: kb `TestSolEscapeDirections` (pins live-galaxy coverage) was already failing before the load.

Related: [[project_pathfinder_frontier_sweep]] · [[reference_pathfinder_drive_mechanics]]
