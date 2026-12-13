# Goldfish Annotated Review Report — round 2

**Target:** `docs/food/DESIGN.md` (full file, lines 1–696, after round 1 fixes and the SSE decision)
**Round:** 2 · **Reviewers:** design_critic, structural, implementation_readiness, codebase_details, zoom_out (Sonnet), all completed.
**Raw counts:** 11 Blockers, 52 Majors, 37 Nits. After deduplication: 34 findings below.
**Round verdict:** not clean (open Blockers and Majors).
**Status:** resolved on 13.12.2026 (user: «auto accept»; [1] → buttons only to the author; [30] → `food:write` dropped). DESIGN.md rewritten; README, REQUIREMENTS, TECH_STORIES aligned.

Settled earlier and not re-opened: full DDL and OpenAPI schemas live in stories (round 1 [7]); SSE from the first release (user decision 13.12.2026); import of all sources at once, voice via Hermes, proposals only, «Шеф» after F0-1 (user decisions).

Categories: **PROPOSE FIX**, **ESCALATE**, **CONTEST**, **DECLINE**.

---

## Blockers

### [1] Bot buttons cannot be pressed by «any participant» — Blocker
*   **Merged:** codebase-2-B1
*   **Scope:** §8 «Действия», §7 «Применение»
*   **Discrepancy:** unibot sends buttons to one DM and rejects presses where `ExpectedUserID != sender` (`unibot/platform/telegram/adapter.go:220`, matrix adapter). Telegram serves private chats only. A second member never sees the button.
*   ***AI Suggestion:*** ESCALATE
*   ***Options:*** (a) bot buttons go only to the speaker or the token owner; other members apply in WebApp; (b) send the proposal to every member's DM, each with its own button; first press wins, others get «уже применено».
*   ***Recommendation:*** (a). Simple, matches the code; the second member sees the proposal in WebApp through the stream.

### [2] `POST /voice` multipart is rejected for cookie sessions — Blocker
*   **Merged:** codebase-2-B2
*   **Scope:** §7 «Голосовая просьба»
*   **Discrepancy:** `internal/httpapi/session.go:59` answers 403 to state-changing cookie requests that are not `application/json`.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** request body is JSON `{audio_base64, mime, screen, week, recipe_id?, step?}`; cap 2 MB of audio (≈ 2,7 MB base64). The CSRF rule stays as is.

### [3] imageproxy has no cache, previews or settings — Blocker
*   **Merged:** codebase-2-B3, zoom-2-8 (part)
*   **Scope:** §12 risk row, §13, F3-4
*   **Discrepancy:** `internal/imageproxy` passes the original through (≤ 8 MiB, 6 parallel, 20 s), only sets `Cache-Control`. Previews and a disk cache do not exist.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** first release shows originals through imageproxy, caching on the client (`Cache-Control` + service worker). Risk row rewritten: load on the 6-parallel limit and size of originals. Previews: listed as later work, not assumed.

### [4] Allergen vocabulary and matching are undefined — Blocker
*   **Merged:** readiness-2-B1, design-2-M5
*   **Scope:** §2 `allergens[]`, §4 step 1, §12
*   **Discrepancy:** no closed list of allergen codes, no synonym source for the raw-text barrier, matching rule unspecified; only «основной» unmatched ingredients trigger exclusion; draft ingredients make a recipe look safe; direct writes (`food:write`) bypass the filter.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** closed list of codes (14 EU allergens: `gluten`, `crustaceans`, `eggs`, `fish`, `peanuts`, `soy`, `milk`, `nuts`, `celery`, `mustard`, `sesame`, `sulphites`, `lupin`, `molluscs`) in `nutrition/allergens.go` with Russian word stems and compound products (соевый соус, майонез, бульонный кубик); matching = stem of a word in normalised `raw`. For a member with allergies, a recipe with **any** unmatched or draft ingredient is excluded. Every path that puts a recipe into the plan runs the check; only a human in WebApp may override with an explicit «всё равно поставить». Test vectors in `nutrition/testdata`.

### [5] Notifications have no data model, schedule or time zone — Blocker
*   **Merged:** readiness-2-B2, codebase-2-M8, codebase-2-M9 (part)
*   **Scope:** §8
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** `food_member_prefs.notify jsonb {weekly: bool, weekly_at: "Sun 18:00", morning: bool, morning_at: "08:00"}`; table `food_notifications_sent (workspace_id, user_id, kind, for_date)` PK for dedupe; job every 5 min under advisory lock; zone from `food_prefs.timezone` (see [18]); empty plan → no weekly message. Delivery through the same `messengerDelivery` via a food-local `Delivery` interface. Button TTL 48 h set explicitly on `unibot.Action`.

### [6] «Купить» double-counts bought items — Blocker
*   **Merged:** readiness-2-B3
*   **Scope:** §5 step 3, step 6
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** step 3 skips «Дома» rows whose `purchase_id` belongs to the same week; a bought line is rendered from `food_purchases.qty`. Test.

### [7] `plan.set` into an occupied slot always fails — Blocker
*   **Merged:** readiness-2-B4, readiness-2-M4, design-2-M9 (leftover part), zoom-2-5 (part)
*   **Scope:** §7 ops, §6 concurrency, §2 `leftover_of`
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** `plan.set` replaces. The proposal stores what the slot held at creation (`expect_recipe_id`, null for empty); on apply, a different value → 409 «план изменился», nothing applied. Replacing or deleting a `cook` entry turns its leftovers into `cook` entries with their own servings. The client merge rule on 409 for plan entries: show the fresh row, the user repeats the action (no automatic merge).

### [8] URL import has no security boundary; bot trigger undefined — Blocker
*   **Merged:** readiness-2-B5, structural-2-2, codebase-2-M7
*   **Scope:** §3 URL import, §8 links, §10 `POST /recipes/import`
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** reuse the imageproxy public-address check for each redirect (≤ 3), http/https only, 2 MB, 10 s, `text/html` only; per-user limit 30/h. Bot: a message with exactly one http(s) URL triggers import; no JSON-LD Recipe → «не нашёл рецепт». Mechanism: a chain of text matchers added to `bot.Router` before the default fallback (`internal/bot/router.go` in the change table). Risk row added.

## Majors

### [9] Mounting `/stream` and `/voice` contradicts the server code — Major
*   **Merged:** codebase-2-M5, codebase-2-M6, codebase-2-N3, design-2-M8
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** both operations stay in `api/openapi.yaml` and are excluded from strict codegen (`output-options.exclude-operation-ids`); handlers in package `httpapi` (`food_stream.go`), registered on `apiMux` before `gen.Handler`, so they go through `sessionMiddleware`; flush via `http.NewResponseController(w).Flush()`. Client: raw `fetch` with `getSessionToken`/`refreshSessionToken` from `web/src/auth/session`, not `authMiddleware`.

### [10] Database plumbing for SSE and import locks — Major
*   **Merged:** codebase-2-M4, design-2-M6 (lock part)
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** new `store.InTxOptions(ctx, pgx.TxOptions, fn)` for `REPEATABLE READ`; listener = standalone `pgx.Connect` with its own reconnect loop (the runner does not restart jobs); import and jobs take a session advisory lock on one connection held via `pool.Acquire` for the whole run.

### [11] SSE protocol carries avoidable parts; composite keys missing — Major
*   **Merged:** zoom-2-2, design-2-M2, readiness-2-M16, readiness-2-N3, readiness-2-N4
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** drop the `resync` event — the server simply closes the stream and the client reconnects to a new snapshot; drop the 4-streams-per-user cap; membership checked at connect and on `member removed` notification. `change` carries `key` (`id`, or `{week, product_key}` for overrides and purchases) and `week`; events for other weeks are not sent. Keep the 256-event queue (needed for slow clients) and the 300 ms `shopping` coalescing. Load estimate added to §14 (events per change ≈ subscribers of that workspace; 1 listener connection per replica).

### [12] Presence table — Major
*   **Merged:** zoom-2-3, design-2-M3
*   ***AI Suggestion:*** CONTEST (partial)
*   ***Justification:*** FR-COLLAB-3 needs presence across replicas; an in-memory set cannot answer the snapshot on another replica. Keep the table. Fix the valid part: `last_seen` set with database `now()`, write only on connect, disconnect and every 30 s.

### [13] Proposal apply: re-validation, memories, identity — Major
*   **Merged:** design-2-M10, readiness-2-M17, design-2-M4 (memories part)
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** apply re-runs validation and the allergen check; any failure rolls back, the proposal stays `pending`, the client shows the reason (`409 {code, op_index, reason}`). `memories` apply only when the applier is the speaker; otherwise they are skipped and the speaker can confirm them later. Request body `{skip_memories: [i]}`. `updated_by` etc. = applier. Rate limit counted from `food_proposals` rows in the last hour (shared by replicas). Voice context candidates: for the slots of the visible week. Error `voice_disabled` when not configured.

### [14] Suggester inputs undefined — Major
*   **Merged:** readiness-2-M1, readiness-2-M2, readiness-2-M3, design-2-M6 (empty pool)
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** «основной ингредиент» = largest by grams excluding staples (ties → first); `food_recipes.protein_kind` stored at import. Slot → `dish_type` map table. Slot servings = `food_prefs.servings` (default = member count). Family stars = mean. `seed` default = ISO year·100 + week. `generate` writes entries: `empty` fills only empty slots, `all` replaces `planned` entries, never `cooked`. Empty candidate pool → relax repeat window to 7 days, then time limit +50 %, then leave slot empty with reason. «До двух» = up to two following lunches that exist.

### [15] Backup exclusion conflicts with user recipes in `food_recipes` — Major
*   **Merged:** readiness-2-M5
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** everything stays in the backup (2–4 GB is acceptable); drop the exclusion from §12 and NFR-REL-5.

### [16] Import details and dependencies — Major
*   **Merged:** readiness-2-M6, readiness-2-M7, readiness-2-M8, readiness-2-M19, codebase-2-M10, codebase-2-M11, zoom-2-17, codebase-2-N1, codebase-2-N5
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** `food_recipes.source_lastmod`; `cursor jsonb` per source; stop rule = > 20 of the last 100 pages failed. `source_id` for `url` = sha256 of the normalised URL, `manual` = UUID. `dedupe_key` computed in SQL (`to_tsvector('russian')`). Dependencies: `parquet-go` (import only), `golang.org/x/net/html` promoted to direct, `encoding/xml` for sitemaps, own minimal robots parser; web: `idb` for IndexedDB; `size-limit` is new work (package.json + Makefile), or the budget is checked by a script. `pg_trgm` is a trusted extension since PG 13 — closes the open question. Reuse `craft_search_text` normalisation (ё→е), and the `cublyverse catalog` command and `craft_catalog_sync_runs` as precedents.

### [17] Change table incomplete — Major
*   **Merged:** codebase-2-M1, codebase-2-M2, codebase-2-M3, codebase-2-M12, codebase-2-N2, codebase-2-N4, codebase-2-N7, readiness-2-M14, structural-2-16 (zoom nit)
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** add `internal/httpapi/server.go` (Deps, FoodService), `session.go` (food HTTP routes stay session-only for PATs), `web/src/features/tokens/tokens.ts` (+ fixtures/tests), `SpaceBar.tsx`/`WorkspaceDialogs.tsx` (no template for food), `internal/bot/router.go`, `internal/store/store.go`, `tools_spaces.go` jsonschema text, `AGENTS.md` (`RequireApp`), `docs/DATABASE.md` stale «00018» line. Migration `00024`: `DROP CONSTRAINT workspaces_app_check` and re-add, Down restores. Generated output listed separately. Missing `food_prefs`/`food_member_prefs` rows read as defaults, created on first write (personal spaces via `DefaultTx` skip `OnCreate`); defaults listed. 409 needs a `Conflict` response schema; `Me.features` optional. Food's own `ResolveSpace` over `workspace.Service.Resolve`; scope check via `mcpserver.RequireScope`.

### [18] Time zone for server logic — Major
*   **Merged:** codebase-2-M9, design-2-M9, readiness-2-N10
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** `food_prefs.timezone` (IANA), set from the browser at onboarding, editable. Week, «сегодня», shelf life, 14-day repeat, notifications all use it. MCP tools take dates; the zone comes from prefs.

### [19] Shopping ops lack `week`; `shop.adjust` target ambiguous — Major
*   **Merged:** readiness-2-M9, structural-2-5, readiness-2-M20
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** ops become `shop.add {week, …}`, `shop.set_qty {week, product_key, qty, unit}` (writes an override that replaces the computed total), `shop.hide {week, product_key}`; `bought` payload is `{week, bought, op_id}` everywhere. Summing: same unit or grams-convertible only; otherwise separate sub-lines; non-numeric rows shown next to the numeric one. Rounding = nearest; < 2,5 g shown as «щепотка/по вкусу» only if the source said so, else «1 г».

### [20] Feedback keyed on `canonical_recipe_id` breaks on re-dedupe — Major
*   **Merged:** readiness-2-M10, zoom-2-10, design-2-N6
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** feedback and favorites keyed on the recipe id the user acted on; aggregated by duplicate group at read time. Re-dedupe changes nothing stored.

### [21] «Приготовили» write-off undefined — Major
*   **Merged:** readiness-2-M11
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** `{writeoff: [{pantry_id, action: subtract|low|out|remove, qty?}]}` with the amount defaulting to the recipe amount converted to the pantry unit when possible; entry status → `cooked`.

### [22] Idempotency scope and offline age — Major
*   **Merged:** readiness-2-M12, design-2-M9, zoom-2-4
*   ***AI Suggestion:*** PROPOSE FIX (zoom's «drop the offline queue» is CONTESTed: NFR-OFF-1 requires offline marks in the store)
*   ***Proposed Edit:*** list the endpoints that take `op_id`: bought, pantry level, pantry adjust, manual add, manual adjust. Client drops queue entries older than 7 days with a notice; hourly job deletes old `food_applied_ops`. Quantities clamp at 0.

### [23] Search semantics — Major
*   **Merged:** readiness-2-M18, design-2-M1 (fallback part)
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** `search` built from title and description; ingredient words map to `ingredient_id` via synonyms and trigram ≥ 0,4, joined through `food_recipe_ingredients`. With `q`: order by rank, then `rating_bayes`; cursor `(score, id)`. `have_share` computed for the returned page. If F3-1 misses 200 ms: precomputed top-N table first, external engine last.

### [24] Span units in step markup — Major
*   **Merged:** readiness-2-M15
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** spans index `text_annotated` in Unicode code points (Go `[]rune`, JS `Array.from`).

### [25] Prompt-injection and egress details — Major
*   **Merged:** design-2-M4
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** confirmation lists every op including `memories` and `feedback.set`; `text_annotated` rendered as plain text, length within 0,7–1,5 of the original; prompts and responses are not logged, only metadata (duration, status, op count).

### [26] Problem, goals, non-goals and security not stand-alone — Major
*   **Merged:** structural-2-1, structural-2-2
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** §0 split into «Проблема», «Цели», «Не цели» with reasons; new §12 rows for URL fetching and token scopes.

### [27] Cross-references and naming — Major
*   **Merged:** structural-2-3, structural-2-4, structural-2-6, design-2-N1, readiness-2-N6
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** «(§9)» → «(§7)» for Vosk; `food_feedback` → `food_feedback_set`; first use of each N-/F-/FR- id linked to its file.

### [28] Alternatives lack some real options — Major
*   **Merged:** design-2-M1, structural-2-7
*   ***AI Suggestion:*** PROPOSE FIX (partial)
*   ***Proposed Edit:*** add rows: separate schema for the catalog; single-replica in-process hub vs LISTEN/NOTIFY; new mini-app vs extending «Склад». Strawman rows rephrased. Embedding ranking — DECLINE (out of scope).

### [29] Legal fallback and crawler identity — Major
*   **Merged:** design-2-M7
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** risk row: if N-1 is negative, the catalog is povarenok dataset + user imports; crawl is opt-in per installation (command run by the owner), UA configurable.

### [30] Drop `food:write` from the first release — Major
*   **Merged:** zoom-2-9, design-2-M5 (direct-write bypass), zoom-2-16
*   ***AI Suggestion:*** ESCALATE
*   ***Discrepancy:*** `food:write` is a second write path no named client needs; it bypasses proposal review.
*   ***Recommendation:*** drop it: MCP gets only `food:read` and `food:propose`; ~9 tools and one scope go away. Claude Code and other clients also work through proposals.

### [31] Optimistic versioning on prefs — Major
*   **Merged:** zoom-2-5
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** prefs without `version`: `PATCH` changes only the fields sent (last write wins per field). Plan entries keep `version` (see [7]).

### [32] LLM pipelines should be staged — Major
*   **Merged:** zoom-2-6
*   ***AI Suggestion:*** CONTEST
*   ***Justification:*** step markup implements the explicit requirement «везде в рецепте указывать сразу сколько чего добавлять»; ingredient resolution feeds the allergen check. Both stay; markup is already background-only with a plain-text fallback.

### [33] «Шеф» too detailed before F0-1 — Major
*   **Merged:** zoom-2-7, structural-2-11
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** keep only the contract (local wake word, local commands, audio leaves only after the word); move AudioWorklet, buffer size and worker details to F9-6; Vosk/Silero leave the dependency list until F0-1; open items consolidated in §15.

### [34] Test plan and file globs — Major
*   **Merged:** readiness-2-M21, codebase-2-M3, codebase-2-N6
*   ***AI Suggestion:*** CONTEST (partial)
*   ***Justification:*** per AGENTS.md each story carries its file list and tests (TECH_STORIES has КП per story). Fix: one line saying so, plus the key cross-cutting tests (allergens, units vectors, stream ordering, two replicas).

## Nits

Applied with the related fixes: povarenok `views = 0` → `n = 0`; placeholder image named; `screen` NULL for MCP proposals; workspace prefs editable by any member; cooked/skipped not counted in shopping (intended, stated); structural layout nits (run-in labels, §0 numbering, metadata line).
DECLINE: magic-number placement (zoom-2-11…15), ASCII diagram fragility, table density.

## Summary

| Category | Count | Items |
|---|---|---|
| PROPOSE FIX | 29 | 2–11, 13–29, 31, 33 (11, 22, 28 partly) |
| ESCALATE | 2 | [1] bot buttons, [30] drop `food:write` |
| CONTEST | 3 | [12] presence table (partial), [32] LLM pipelines, [34] test plan (partial) |
| DECLINE | nits | see above |

## Resolution (round 2)

*   **PROPOSE FIX (29):** applied.
*   **ESCALATE [1]:** bot buttons go only to the proposal's author; others apply in WebApp.
*   **ESCALATE [30]:** `food:write` and the direct-write MCP tools are removed from the first release.
*   **CONTEST [12], [32], [34]:** settled as justified above.
