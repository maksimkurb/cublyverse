# Goldfish Annotated Review Report — round 4

**Target:** `docs/food/DESIGN.md` (lines 1–956, after round 3)
**Reviewers:** design_critic, structural, implementation_readiness, codebase_details, zoom_out (Sonnet), all completed.
**Raw counts:** 0 Blockers, 9 Majors, 36 Nits. After deduplication: 8 Majors. structural and zoom_out raised no Majors.
**Round verdict:** not clean.
**Status:** resolved on 13.12.2026 (autonomous run, auto accept).

## Majors

| # | Finding (merged ids) | Category | Resolution |
|---|---|---|---|
| 1 | Personal part of a proposal (memories, feedback) has no state after another member applies (design-1, readiness-1) | PROPOSE FIX | `personal_status` none/pending/applied/dropped; `apply-personal` / `drop-personal` for the author only; expiry and departed author → dropped. |
| 2 | `op_id` retry cannot find a created row (readiness-2) | PROPOSE FIX | Client-generated row `id` on create. |
| 3 | `seed` effect and fish/legume rule undefined (readiness-3) | PROPOSE FIX | Seeded jitter ±0,3; post-pass repair for fish then legume. |
| 4 | `pantry.upsert` has no match key (readiness-4) | PROPOSE FIX | Match on `(ingredient_id, location)` or normalised name; replace values. |
| 5 | `OnMemberRemoved` hook mechanics contradict the code (codebase-1) | PROPOSE FIX | Registry signature; `RemoveMember` keeps `app`; `Delete` rewritten on `InTx`. |
| 6 | Bot space resolution contradicts `Resolve`/`DefaultTx` (codebase-2) | PROPOSE FIX | `Service.List(AppFood)`: one / personal / ask with buttons / none → message; food wraps the `Resolve` error; no `DefaultTx`. |
| 7 | Audit user FKs unspecified (codebase-3) | PROPOSE FIX | Personal data CASCADE, audit columns SET NULL. |
| 8 | `netguard` API and test seam (codebase-4) | PROPOSE FIX | `WebURL`, `Control(ports)`, `CheckRedirect(max)`; imageproxy keeps 5 redirects and `control` seam; test moves. |

## Nits applied

ISO week-year seed; `cooked` double tap → 409, non-convertible unit → `low`, no write-off for leftovers; connection budget reconciled in §14 (voice lock connections included); two-key advisory lock and accepted 32-bit collision risk; voice context cap 12k tokens, 3 candidates per slot; initial `food ingredients resolve` command; safe canonical version in duplicate groups and grouping excluded for poorly matched recipes; «по вкусу» lines map to staples; WebApp voice proposals not mirrored to the bot; `PrincipalID` must be set; periodic `presence`; «Шеф» on-device rules apply only when F0-1 passes; `Me.features` is new; shared `Conflict` beside inline 409s; `tools_spaces.go` three strings; `pgx.Connect` from pool config; `.env.example` uncommented; sqlc `pg_trgm` risk row; craft adjust SQL location; cuisine reference; notification delivery sentence; candidates per meal; no past days in generate; off-schedule entries; search score denominator; `GET /recipes` equipment and «есть дома» filters.

## Declined

Altitude nits (exact formulas, handler details, long change table): settled in round 3 — constants are the contract and are owned by the named files.
