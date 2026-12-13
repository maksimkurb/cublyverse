# Goldfish Annotated Review Report

**Target:** `docs/food/DESIGN.md` (full file, lines 1–313)
**Round:** 1 · **Reviewers:** design_critic, structural, implementation_readiness, codebase_details, zoom_out (Sonnet), all completed.
**Raw counts:** 13 Blockers, 41 Majors, 29 Nits. After deduplication: 27 findings below (several reviewers often raised the same problem; the merged ids are listed per finding).
**Round verdict:** not clean (open Blockers and Majors).
**Status:** resolved on 13.12.2026 (user: «auto accept»). All PROPOSE FIX items applied; DESIGN.md rewritten, sibling docs (README, REQUIREMENTS, TECH_STORIES, USER_STORIES) aligned.

Categories: **PROPOSE FIX** (valid, edit proposed), **ESCALATE** (a product decision only the user can make, with a recommendation), **CONTEST** (the reviewer is wrong, evidence cited), **DECLINE** (a nit, recorded without a fix).

---

## Blockers

### [1] Mandatory spec sections are missing — Blocker
*   **Merged:** structural-1-1, structural-1-2, structural-1-3, design-1-B1
*   **Affected Scope:** whole document (lines 1–11)
*   **Discrepancy:** No Problem / Goals / Non-Goals, no Alternatives Considered, no Risks & Mitigations. Several design choices (Postgres search, SSE, deterministic suggester, proposals, on-device Vosk, local catalog copy, lazy LLM markup) are stated with no rejected option.
*   **Rationale:** feature-spec-standard: the Alternatives Rule and the Risks & Limits rule are hard requirements.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Justification:*** Valid. README holds the goals, but the spec must at least summarise them and link to them, and the alternatives are not written down anywhere.
*   ***Proposed Edit:***
    *   New §0 «Задача и границы»: 4 lines plus a link to README «Цель и границы».
    *   New section «Альтернативы»: one row per decision (search engine vs Postgres, SSE vs polling, LLM planner vs deterministic, Web Speech API / server STT stream vs Vosk, links-only vs local catalog, agent direct writes vs proposals, batch vs lazy markup), each with a concrete trade-off.
    *   New section «Риски»: table of risk, impact and mitigation, covering prompt injection, STT/LLM outage, legal risk, source markup changes, dedupe false positives, allergen misses, DB size, cost.

### [2] Agent trust and authorisation model is inconsistent — Blocker
*   **Merged:** design-1-B3, zoom-1-2, codebase-1-B4, readiness-1-9 (part), zoom-1-8, readiness-1-10, codebase-1-N1
*   **Affected Scope:** §7 lines 198–228, §8 lines 253–275
*   **Discrepancy:**
    *   «свой PAT» for Hermes: a PAT belongs to one user, so it is unclear whose it is and how it is bound to the speaker's space.
    *   There are two paths that create proposals: one server-side from JSON, one through `food_propose` over MCP.
    *   `food_proposal_apply` is exposed over MCP, and direct write tools exist, so an agent can bypass «Применить».
    *   Imported recipe text can carry prompt injection into `ops`.
    *   Scopes `food:*` are not registered in `internal/auth/tokens.go` or in the OpenAPI scope enum.
*   **Rationale:** NFR-SEC-1 and NFR-SEC-7, FR-VOICE-7; the requirement «изменения от агента — только с подтверждением» is enforced only by skill text.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Justification:*** Valid and serious. One model, enforced by scopes:
    *   **Voice flow:** the server sends Hermes a compact context snapshot (shown week, «Дома», «Купить», the speaker's preferences, and the top candidates from `food_plan_suggest`) and asks for a JSON `{reply, ops, memories}` through tool calling. In this flow Hermes needs no MCP access and no PAT. The proposal is always created by the server on behalf of the speaker.
    *   **Chat with Hermes:** the user creates a PAT for Hermes with `food:read` and a new `food:propose`. With `food:propose` the agent can only create proposals.
    *   **Direct writes:** `food_plan_set`, `food_shopping_*`, `food_pantry_upsert` and the like require `food:write`. They are meant for the user's own trusted clients (for example Claude Code). Hermes is not given this scope.
    *   **Applying a proposal:** only a human session (WebApp cookie or Bearer, or a bot button). There is no `food_proposal_apply` MCP tool.
    *   **Prompt injection:** the human review screen is the mitigation, and ops are validated against the module's operations and the speaker's space.
    *   **Other changes:** list the scope registration (`tokens.go`, `APITokenScope` enum, consent text, `docs/MCP.md`), and drop `food_prefs_remember` (covered by `memories` in proposals and by `food_prefs_set`).
*   ***Proposed Edit:*** Rewrite §7 «Голосовая просьба» and §8 accordingly. Add a «Доступ агента» subsection with a scope × tool table.

### [3] Allergen ban fails open on unmatched ingredients — Blocker
*   **Merged:** design-1-B2, zoom-1-5 (part)
*   **Affected Scope:** §2 lines 46, 49; §3 lines 99–101; §4 lines 131–134
*   **Discrepancy:** Allergens live on `food_ingredients`. A recipe line with `ingredient_id NULL` is invisible to the filter. LLM-created dictionary rows (with allergens) are checked only for format.
*   **Rationale:** FR-CAT-7 is a hard ban. A miss puts an allergen dish in front of someone with an allergy.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Justification:*** Valid. Make the check fail-closed:
    *   If a workspace member has allergens, a recipe with any unmatched main ingredient is excluded from auto-suggestion and marked «состав не проверен» in search.
    *   A raw-text check of each allergen's synonym list against `raw` acts as a second net.
    *   LLM-proposed dictionary rows go in with `status = draft` and are not used for allergen or nutrient decisions until a human approves them in a small admin list.
    *   Add a test for the unmatched case.
*   ***Proposed Edit:*** Add the rule to §4 step 1 and §3 «Разбор ингредиентов». Add `status` to `food_ingredients`.

### [4] Real-time layer (SSE + LISTEN/NOTIFY) is new infrastructure, and its mechanics are wrong — Blocker
*   **Merged:** zoom-1-1, codebase-1-B2, readiness-1-5, design-1-M1, structural-1-8 (food_events)
*   **Affected Scope:** §6 lines 169–180, §9 line 294, §2 (missing `food_events`)
*   **Discrepancy:** Nothing like this exists in the repo. The design has these errors and gaps:
    *   The channel name `food_ws_<uuid>` is invalid as an unquoted identifier.
    *   LISTEN needs a dedicated connection outside the pool.
    *   A NOTIFY sent after commit is lost if the process dies.
    *   `Last-Event-ID` with sequence ids can skip events.
    *   `EventSource` cannot send a Bearer token, and the Mini App holds its token only in memory.
    *   The strict-server codegen does not model streaming responses.
    *   Presence does not work across replicas.
    *   `food_events` is not in §2.
*   **Rationale:** FR-COLLAB-2 (within 2 s) for a household of 2–4 people. Polling on `version`/`updated_at` meets it with no new infrastructure.
*   ***AI Suggestion:*** ESCALATE (a product and infrastructure decision)
*   ***Justification:*** Both options are valid. **Recommendation: polling in v1.**
    *   While a food screen is visible, the client calls `GET /food/changes?since=<cursor>` every 2 s and on focus. The response has the changed rows and a new cursor (`updated_at` + id).
    *   Presence: a per-user `last_seen` heartbeat is updated by the same request, so «кто в модуле» means last seen within 10 s.
    *   No `food_events` table, no LISTEN/NOTIFY, no SSE.
    *   SSE can be added later behind the same client cache-update function if polling turns out not to be enough.
    *   If you choose SSE, the fix instead specifies:
        *   one `food` channel through `pg_notify`, with workspace filtering in the application;
        *   a dedicated LISTEN connection with reconnect;
        *   NOTIFY and the journal written inside the transaction;
        *   a per-workspace gap-free counter;
        *   a fetch-streaming client;
        *   a hand-mounted handler outside the strict server;
        *   presence through heartbeats.
*   ***Proposed Edit:*** Depends on the answer. §6 is rewritten either way, and the `food_events` table is either removed or defined.

### [5] The `food` space app does not exist in the workspace model — Blocker
*   **Merged:** codebase-1-B1, readiness-1-11 (RequireApp)
*   **Affected Scope:** §1 lines 31–34, §6 line 166, §8 line 255
*   **Discrepancy:**
    *   `internal/workspace/workspace.go` knows only `AppWarehouse` and `AppReminders`.
    *   Migration `00015_spaces.sql` has `CHECK (app IN ('warehouse','reminders'))`.
    *   The OpenAPI `SpaceApp` enum, `web/src/features/workspaces/apps.ts`, `OnCreate` seeding and the `spaces_list` texts in `internal/mcpserver/tools_spaces.go` all need the new app.
    *   The check must be `RequireApp(..., AppFood)`, not `Require`, otherwise a warehouse space id passes as a food space.
*   **Rationale:** the Zero-Decision Rule. The implementer would have to find this alone.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Justification:*** Valid. I verified `AppWarehouse` and `AppReminders` in `workspace.go`.
*   ***Proposed Edit:*** New section «Изменения в существующем коде», with:
    *   `AppFood` and the migration widening the CHECK;
    *   the `SpaceApp` enum and `apps.ts` entry (name, onboarding and sharing text);
    *   `OnCreate` seeding `food_prefs` with defaults;
    *   the `spaces_list` description;
    *   `RequireApp` and reuse of `ResolveSpace` from craft for the MCP `space` argument;
    *   the scope registration (from [2]).
    *   Replace `Require` with `RequireApp` in §6.

### [6] Bot voice messages are not supported by unibot — Blocker
*   **Merged:** codebase-1-B3, readiness-1-12 (bot part), design-1-M4 (part)
*   **Affected Scope:** §1 line 14, §7 lines 201, 224
*   **Discrepancy:** The Telegram `tgMessage` carries only `Text`, and Matrix is text-only. Receiving voice needs new event types, file download in both adapters, and Matrix E2EE media decryption. The bot handler timeout of 30 s may be too short for STT, Hermes and proposal creation.
*   **Rationale:** FR-VOICE-2 (priority S) depends on work that is not planned.
*   ***AI Suggestion:*** ESCALATE
*   ***Justification:*** This is scope. **Recommendation:** keep bot voice out of the first release.
    *   Move FR-VOICE-2 to L and add a separate story «unibot: voice messages (Telegram, Matrix with E2EE)».
    *   Bot buttons for proposals that were created in the WebApp (FR-NOTIFY-4) stay, since text and buttons already work.
    *   If you want bot voice in v1, the fix adds the unibot work to §1 and to the stories. The voice handler then runs asynchronously: the bot first answers «Слушаю…» and edits that message when the result is ready, so the 30 s handler timeout no longer applies.
*   ***Proposed Edit:*** Depends on the answer.

### [7] File boundary, keys, JSONB shapes and API contract are left open — Blocker (readiness); Major (codebase)
*   **Merged:** readiness-1-1, readiness-1-2, readiness-1-3, codebase-1-M4, structural-1-6, zoom-1-9, zoom-1-14
*   **Affected Scope:** §1 tree lines 13–29, §2 lines 36–72, §9 lines 277–294, disclaimer lines 8–9
*   **Discrepancy:**
    *   No file list.
    *   No PK, unique keys or FKs: `(workspace_id, day, slot)`, feedback and favorites keys, `(source, source_id)`.
    *   JSONB shapes are undefined: `meals`, `notes`, `ops`, `memories`, `timers`, `base_versions`.
    *   `food_events` and an unmatched-ingredient queue table are missing.
    *   §9 has gaps and inconsistencies:
        *   there is no way to create a plan entry;
        *   `cooked`, comments, uncheck and export are missing;
        *   pantry and shopping are written with `…`;
        *   the path prefix differs between lines 201 and 215.
    *   The disclaimer «имена могут уточниться» hands design decisions to the implementer.
*   ***AI Suggestion:*** PROPOSE FIX (scoped). The full DDL and OpenAPI demand is contested.
*   ***Justification:*** Per `AGENTS.md`, `api/openapi.yaml` is written first in each story («Change the spec first»), so request and response schemas belong in the stories, not in the design. But keys, constraints, JSONB shapes, endpoint coverage and the file map are design decisions and must be fixed here.
*   ***Proposed Edit:***
    *   (a) Replace the disclaimer with «Точные схемы запросов — в `api/openapi.yaml` в каждой стори; имена таблиц, ключи и операции ниже обязательны».
    *   (b) Add a «Ключи и ограничения» column or list for every table:
        *   unique `(workspace_id, day, slot)`;
        *   `(workspace_id, recipe_id, user_id)` for feedback;
        *   unique `(source, source_id, coalesce(workspace_id))`;
        *   `slot` as text that must exist in `food_prefs.meals`;
        *   `ON DELETE` policies.
    *   (c) JSONB shapes as short TS-like type lines.
    *   (d) Add `food_ingredient_unmatched`, and remove or define `food_events` per [4].
    *   (e) Full §9 table:
        *   `PUT /plan/{day}/{slot}` as an upsert;
        *   `POST /plan/{day}/{slot}/cooked`;
        *   comments;
        *   `PUT /shopping/{sid}/checked` with `{checked: bool}`;
        *   `GET /shopping/export`;
        *   concrete pantry and shopping paths;
        *   one prefix, `/api/v1/workspaces/{id}/food`.
    *   (f) A «Файлы» table per layer:
        *   migrations;
        *   `internal/store/queries/food_*.sql`;
        *   `internal/httpapi/food.go`;
        *   `internal/auth/tokens.go`;
        *   `internal/config`;
        *   `internal/workspace`;
        *   `internal/mcpserver/tools_spaces.go`;
        *   `web/src/features/food/*` and `registry.ts`;
        *   `skills/meal-planner/SKILL.md`;
        *   the docs.

### [8] Concurrency: `version` and 409 versus increments and offline replay — Blocker
*   **Merged:** readiness-1-4, design-1-M2 (idempotency), zoom-1-13, codebase-1-M6, readiness-1-15 (part)
*   **Affected Scope:** §2 lines 71–72, §6 lines 177–180
*   **Discrepancy:**
    *   If «+1» carries a version, the second of two parallel increments gets 409; if it does not, the doc does not say so.
    *   Toggles are not idempotent on offline replay.
    *   No 409 error shape is defined.
    *   It is not stated which tables carry `version`.
    *   The craft `adjust` endpoints are an existing increment precedent that the doc ignores.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Justification:*** Valid. Three explicit kinds of operation:
    *   **Quantities:** delta operations `adjust {delta}` with no version, applied as atomic `qty = qty + $delta`, as in craft `/inventory/{id}/adjust` and `craft_stock_adjust`.
    *   **States:** set-state operations (`checked: true|false`, `level: low`) with a client `op_id` for idempotency (a `food_applied_ops` table with a short TTL) and no version.
    *   **Optimistic `version`:** only plan entries, preferences and proposals. A 409 returns `Error{code:"conflict"}` plus the current row; this new error shape is added to OpenAPI.
    *   The offline queue replays only operations of the first two kinds.
*   ***Proposed Edit:*** Rewrite §6 «Конфликты». Add `version` only to those tables in §2.

### [9] Scoring, ranking and label formulas have no constants and mismatched units — Blocker (readiness); Major (design)
*   **Merged:** readiness-1-7, design-1-M9, zoom-1-11, zoom-1-5 (label_thresholds, familiarity)
*   **Affected Scope:** §3 lines 109–125, §4 lines 127–144
*   **Discrepancy:**
    *   `C`, the povarenok likes and views mapping, the `familiarity` weights and the nine score weights have no values.
    *   No protein or dish-type field exists, yet «белок», «рыба», «бобовые», «суп/рагу» are used.
    *   `low_fat` mixes per-portion and per-100 g units.
    *   `partial` has no column.
    *   The 14-day window, `seed`, the varka-vprok parameters and the `never_*` behaviour (exclude vs penalise) are undefined, and FR-COLLAB-5 conflicts with the design on «не ем».
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Justification:*** Valid. Starting constants go in one file, `suggest/weights.go`. They are not configurable, and N-2 and N-5 tune them.
*   ***Proposed Edit:***
    *   **Rating:**
        *   povarenok: map likes per 1000 views onto 3.5–4.8 (formula in the doc);
        *   recipes with neither votes nor likes get `m` of their source and `n = 0`;
        *   `C = 50`.
    *   **`low_fat`:** at most 10 g of fat per portion for every source.
        *   For povarenok, portion = dish ÷ portions when portions are given (88k recipes).
        *   Otherwise compute from the ingredients.
        *   If neither works, no label is set.
    *   **Fields and data:**
        *   add `fiber_partial bool` and `dish_type` (`soup`, `stew`, `main`, `side`, `salad`, `breakfast`, `bake`, `dessert`, `drink`) to recipes;
        *   add `protein_kind` (`chicken`, `beef`, `pork`, `fish`, `legume`, `dairy`, `egg`, `none`) to ingredients;
        *   drop `label_thresholds` (FR-SET-5 is L).
    *   **`familiarity`:** replace with:
        *   a cuisine allowlist from `food_prefs.cuisines_prefer`;
        *   a `food_known_dishes` seed (N-2) matched by `dedupe_key`.
    *   **Exclusions and penalties:**
        *   allergens and `never_*` (FR-COLLAB-5 says «не ем» strongly lowers the weight; the design treats it as exclusion, and keeping exclusion is safer, so fix FR-COLLAB-5 to say «исключает»);
        *   `dislike` gives −2;
        *   each reason gives −1 for matching tags.
    *   **14-day window:** entries with status planned or cooked.
    *   **Seed:** stored with the generation request.
    *   **Varka vprok:** `dish_type ∈ {soup, stew}` gives 1 cook plus up to 2 leftovers on the following lunches.

### [10] Import pipeline: runner, single instance, dependencies, incremental sync — Blocker (readiness); Major (codebase, zoom)
*   **Merged:** readiness-1-6, zoom-1-3, zoom-1-4, codebase-1-M1, codebase-1-M3, design-1-M5 (lastmod, locks), design-1-N4
*   **Affected Scope:** §3 lines 74–125, §11
*   **Discrepancy:**
    *   The craft `CatalogSyncJob` is a weekly sync of small catalogs, not a multi-day resumable crawl, so the reuse claim is overstated.
    *   Missing:
        *   a guard against several replicas running the same job;
        *   an opt-in flag like `CRAFT_CATALOG_SYNC`;
        *   a cursor format;
        *   `lastmod`/hash-based incremental updates;
        *   named dependencies: a parquet reader, a lemmatizer, `pg_trgm` and the text search config;
        *   the import-time LLM config (separate from Hermes or not);
        *   a «remove source» command.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Justification:*** Valid.
*   ***Proposed Edit:***
    *   **Running the import:**
        *   the initial load is a one-shot CLI: `cublyverse food import <source>` and `food import status`;
        *   an incremental job runs behind `FOOD_IMPORT_SYNC=1`, like craft;
        *   both take `pg_try_advisory_lock(hash('food_import_'||source))`.
    *   **Incremental updates:** cursor = sitemap URL index; update by sitemap `lastmod` and `content_hash`.
    *   **Dependencies:** `github.com/parquet-go/parquet-go` (CLI only); `pg_trgm` via migration; `to_tsvector('russian', …)` with synonyms from `food_ingredients`; no separate lemmatizer — `dedupe_key` uses the Russian Snowball stem.
    *   **LLM:** import-time LLM reuses `FOOD_AGENT_*` with a separate model variable, `FOOD_ENRICH_MODEL`.
    *   **Removing a source:** `cublyverse food source disable <code>` hides the source's recipes (soft delete, see [15]).
    *   State plainly how this differs from craft.

---

## Majors

### [11] «Купить» recompute: concurrency and logic holes — Major
*   **Merged:** zoom-1-7, design-1-M2, readiness-1-8
*   **Affected Scope:** §5 lines 146–162
*   **Discrepancy:**
    *   Concurrent recomputes can create duplicate rows.
    *   Marking an item «куплено» adds it to «Дома», and the next recompute then deletes or shrinks the checked line.
    *   A manual row and a plan row for the same product double-count.
    *   Spoons and millilitres cannot be summed without density.
    *   `ingredient_id NULL` has no merge key.
    *   Staples have no pantry rows.
*   ***AI Suggestion:*** PROPOSE FIX (zoom_out's derived model)
*   ***Justification:*** Computing «Купить» on read removes the whole class of problems:
    *   **What is stored:**
        *   manual rows (`food_shopping_manual`);
        *   purchases (`food_purchases`: week, product key, qty, by, at, linked pantry row) — a purchase adds to «Дома»; uncheck deletes it and reverts the pantry change;
        *   `food_shopping_overrides` (product key → set qty or hidden) for manual edits of plan lines.
    *   **What is computed:** «Купить» for the week = (plan needs − pantry, including what was bought this week) + manual rows, grouped by product key (`ingredient_id`, or normalised `name`). A bought line shows as struck through, because its purchase record exists.
    *   **No recompute transaction:** nothing to recompute in a transaction, nothing to lock, no `needed_for` writes.
    *   **Units:** volume units are converted through a new `food_ingredients.ml_grams`; without it lines stay separate.
    *   **Staples:** inferred from `staple` unless a pantry row says `out`.
*   ***Proposed Edit:*** Rewrite §5. Replace the `food_shopping_items` table with the three tables above. Update F6-2/F6-3 later.

### [12] Proposal lifecycle and apply rules are underspecified — Major
*   **Merged:** design-1-M3, readiness-1-9
*   **Affected Scope:** §2 line 69, §7 lines 211–228
*   **Discrepancy:**
    *   No rule for who may apply.
    *   No atomic `pending→applied`.
    *   `base_versions` cannot cover ops that create rows.
    *   A 30-day apply window is risky.
    *   A bot button limited to the speaker blocks the second member.
    *   The op payload schemas and the MCP-proposal «speaker» are undefined.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   **Who applies:** any member of the space; the button checks membership, not `PrincipalID`.
    *   **Atomic apply:** `UPDATE … SET status='applied' WHERE id=$1 AND status='pending' RETURNING`.
    *   **Creates:** ops that create rows rely on unique keys (slot, product key); a conflict fails the whole proposal.
    *   **Lifetime:** can be applied within 48 h; the transcript is kept 30 days; a cleanup job runs under an advisory lock.
    *   **Bot buttons:** TTL 48 h.
    *   **MCP proposals:** the «speaker» is the PAT owner.
    *   **Payloads:** one line per op.

### [13] Image storage contradiction (`FOOD_IMAGE_STORE`, `image_key`) — Major
*   **Merged:** zoom-1-10, codebase-1-M2, design-1-M10 (part), readiness-1-16 (part)
*   **Affected Scope:** §2 line 45, §3 line 85, §7 line 194, §10 line 304
*   **Discrepancy:** imageproxy is a stateless signed proxy with no storage, and NFR-OPS-4 says «не скачиваем заранее». Trying povarenok images through the proxy conflicts with «защиту не обходим».
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   Drop `FOOD_IMAGE_STORE` and `image_key`; keep `image_url` shown through imageproxy.
    *   For povarenok (403), do not request images at all: show a placeholder.
    *   Note the imageproxy cache size for a 300k-image catalogue as a risk.

### [14] Bot, notifications and onboarding have no design section — Major
*   **Merged:** design-1-M4, structural-1-7 (section placement)
*   **Affected Scope:** whole document
*   **Discrepancy:** None of these is designed:
    *   `food.*` actions;
    *   import by link through the bot;
    *   the FR-NOTIFY jobs;
    *   onboarding (FR-SET-6).
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   New section «Бот и уведомления»:
        *   the `food.` action prefix: `food.apply`, `food.reject`, `food.open`;
        *   recipe links handled as text messages;
        *   the notification jobs, reusing the reminders delivery mode and run under a lease like reminders;
        *   onboarding as a WebApp flow that writes `food_prefs` / `food_member_prefs`.
    *   Move the wake-lock subsection from §7 to §10.

### [15] Deletes, foreign keys and re-import invalidation — Major
*   **Merged:** design-1-M5, design-1-N1, design-1-N2
*   **Affected Scope:** §2, §3
*   **Discrepancy:**
    *   Disabling a source would delete recipes referenced by plans and feedback.
    *   Re-import reorders `pos` and breaks `refs`.
    *   `(source, source_id)` collides across workspaces.
    *   Feedback and the 14-day rule split across duplicate versions.
    *   Undefined: what happens to plan entries when a meal is removed, deletion of a `leftover_of` source entry, and a member leaving the space.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   **Recipes are never deleted.** They get `hidden_at`; plan entries keep a `title` snapshot.
    *   **Re-import:** a change of `content_hash` clears the step annotations.
    *   **Scope of feedback:** feedback, favourites and the 14-day rule work on the canonical group.
    *   **Removing a meal:** existing entries stay, are shown as «вне расписания», and the UI offers to move them.
    *   **Deleting a cook entry:** its leftovers become standalone entries.
    *   **A member leaves:** their preferences stop applying; the next generation respects that.
    *   (The unique-key part is covered in [7].)

### [16] LLM cost, rate and fidelity limits — Major
*   **Merged:** design-1-M6, zoom-1-6
*   **Affected Scope:** §3 lines 98–107, §7, §11 line 312
*   **Discrepancy:**
    *   Step markup runs on first open, which sits in the critical path of a core screen.
    *   There is no single-flight, budget or rate limit.
    *   The rewrite can silently change quantities, times or temperatures.
    *   `/voice` has no audio limits.
    *   Privacy and retention for data sent to STT and the agent are not stated.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   **When markup runs:** only in the background, on plan add or import, never on open. Single-flight per recipe; a daily budget `FOOD_ENRICH_DAILY_LIMIT`.
    *   **Rewrite validation:** the rewritten text must keep every number and unit of the original, otherwise it is rejected.
    *   **`/voice` limits:** at most 60 s / 2 MB; 30 requests per hour per user.
    *   **Privacy:** a «Приватность» paragraph — audio goes to the STT service; preferences, allergies and the transcript go to the agent; audio is not stored; the transcript is kept 30 days.

### [17] «Шеф» reads as decided before the F0-1 prototype, and buffer and model details are missing — Major
*   **Merged:** design-1-M7, zoom-1-12, readiness-1-13
*   **Affected Scope:** §7 lines 230–251
*   **Discrepancy:**
    *   A grammar-restricted recognizer cannot capture free phrases; that needs a pre-roll ring buffer.
    *   There are no decision criteria for F0-1.
    *   Model hosting is unstated, against the 60 KB chunk budget.
    *   Client-side scaling in TS duplicates the Go `units` package with no parity plan.
    *   The video fallback is questionable.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   Mark the subsection «черновик до F0-1» and add decision criteria: wake-word recall ≥ 90 % at 60 dB noise, false triggers ≤ 1 per 10 minutes, model ≤ 50 MB.
    *   **Audio capture:** an AudioWorklet ring buffer of 8 s. Two recognizers, one free-form and one with the grammar. Only the segment after the wake word leaves the device.
    *   **Model hosting:** served from the same origin as static files, outside the JS chunk, cached with the Cache API.
    *   **`units` parity:** `units` in Go and TS share a JSON test-vector file.
    *   **Wake lock:** the video fallback is dropped. Without wake lock, show a banner.
    *   Add the placeholder «Результаты F0-1».

### [18] Performance claims have no supporting design — Major
*   **Merged:** design-1-M8, zoom-1-4 (search), readiness-1-7 (suggester loading)
*   **Affected Scope:** §2 lines 53–55, §4, §11
*   **Discrepancy:**
    *   The search configuration and the query shape are unspecified.
    *   The suggester's candidate loading against the 1 s p95 is undefined.
    *   The 2–4 GB estimate has no breakdown.
    *   It is unclear whether the catalogue belongs in the backup.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   **Search:**
        *   name search: generated `tsvector('russian')` with GIN, plus `pg_trgm` for typos;
        *   ingredient search: a join through `food_recipe_ingredients.ingredient_id`, not text;
        *   the «есть дома» filter is applied to the top 500 by rank.
    *   **Suggester:** SQL pre-filter (meal, equipment, allergens, `hidden_at IS NULL`) → the top 2,000 by `rating_bayes` → scoring in memory.
    *   **Size:** a row-size breakdown.
    *   **Backup:** catalog tables are excluded from the regular backup (they can be re-imported), workspace tables are included. Change NFR-REL-5 to say so.

### [19] Authorisation details: catalog writes, allergy visibility, recipe-by-id — Major
*   **Merged:** readiness-1-11
*   **Affected Scope:** §6 lines 164–168
*   **Discrepancy:**
    *   Catalog rows must be read-only and rejected for PATCH.
    *   Recipes from another space must look non-existent.
    *   Allergy data of other members is read by everyone, and the API shape for that is not defined.
    *   It is ambiguous whether `GET /recipes/{rid}` returns a recipe that contains an allergen.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   **Catalog writes:** a catalog row returns 403 on PATCH (`catalog_read_only`).
    *   **Visibility:** all queries use `workspace_id = $ws OR workspace_id IS NULL`.
    *   **Recipe with an allergen:** `GET /recipes/{rid}` returns it with a warning banner. Search and the suggester exclude it.
    *   **Allergies of other members:** `GET /prefs` returns them without free-text notes, because the suggester needs them and members see the reason for exclusions.

### [20] Voice-flow parameters are missing — Major
*   **Merged:** readiness-1-12, codebase-1-M5
*   **Affected Scope:** §7 lines 184–228
*   **Discrepancy:** Missing:
    *   STT formats, language and timeouts;
    *   the SSE event names and error codes for `/voice`;
    *   how the client learns that voice is enabled;
    *   whether `FOOD_*_BASE_URL` includes `/v1`;
    *   the `FOOD_IMPORT_DELAY` type and default;
    *   which week is passed as context;
    *   what happens to ops outside the screen.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   **STT request:** `language=ru`; webm/opus is sent as is (OpenAI-compatible STT accepts it); timeouts are 10 s for STT and 25 s for the agent.
    *   **`/voice` events:** `transcript`, `proposal`, `error{code: stt_failed | agent_failed | agent_invalid}`, keepalive.
    *   **Voice availability:** `GET /me` gets `features.food_voice: bool` in OpenAPI.
    *   **Base URLs:** without `/v1`.
    *   **`FOOD_IMPORT_DELAY`:** a duration, default `2.5s`.
    *   **Context week:** the week shown on screen, sent by the client.
    *   **`screen`:** only a hint; all module ops are allowed.

### [21] Units, rounding and plurals are unspecified — Major
*   **Merged:** readiness-1-14, design-1-N5
*   **Affected Scope:** §1 `units/`
*   **Discrepancy:** Undefined:
    *   the rounding table;
    *   volumes;
    *   Russian plural forms;
    *   whether `grams` or `qty` wins;
    *   scaling of `qty_max` ranges;
    *   numbers inside raw step text, which are not rescaled.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   **Rounding:** below 50 g to 5 g; 50–1000 g to 10 g; above 1000 g as kg with one decimal; pieces and spoons to ½; ml like g.
    *   **Plurals:** the three Russian forms come from the unit dictionary.
    *   **Units:** `qty`/`unit` win for display; `grams` is used for summing.
    *   **Ranges:** both ends scale.
    *   **Numbers in raw step text:** not rescaled; a «×2» hint is shown next to them when portions ≠ base. Accepted as a limitation.

### [22] Offline queue and cache design — Major
*   **Merged:** readiness-1-15
*   **Affected Scope:** §10 lines 296–306
*   **Discrepancy:**
    *   No conflict rule on replay.
    *   No photo cache strategy, and no service worker exists.
    *   No tool for the bundle budget check.
    *   The event kinds are not enumerated.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   **Replay:** only `op_id` operations are queued (see [8]); a replay conflict is impossible by construction.
    *   **Caching:** the recipe for cooking goes to IndexedDB; step photos go to the Cache API through a small service worker scoped to `/api/v1/images` (new); the recipe stays available without it.
    *   **Bundle budget:** checked by `size-limit` or a Vite plugin, named in F8-1.
    *   **Change kinds:** `plan`, `pantry`, `purchase`, `manual`, `prefs`, `proposal`.

### [23] Structural cross-references and sources — Major
*   **Merged:** structural-1-5, structural-1-9, structural-1-10, codebase-1-N3
*   **Affected Scope:** lines 44, 51, 119, 243, 251; §3 counts; glossary terms
*   **Discrepancy:**
    *   N-2, F0-1, NFR-LEGAL-3 and NFR-REL-1 are not linked.
    *   The 154k / 58k / 167k numbers have no source.
    *   Hermes, «плашка», «варка впрок» and `Job` are not defined at the point of use.
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** Link the IDs to their files, cite `SOURCES.md` for the numbers, and link the README glossary on first use.

### [24] YAGNI in the base schema — Major
*   **Merged:** zoom-1-5 (rest)
*   **Affected Scope:** §2, §3
*   **Discrepancy:** `label_thresholds` (L), `familiarity`, comments (S), the daily LLM dictionary batch and F11 learning sit in the base design.
*   ***AI Suggestion:*** PROPOSE FIX (partial). Comments are contested.
*   ***Justification:*** `label_thresholds` and `familiarity` are dropped by [9], and the LLM batch is gated by [3]. Comments stay: FR-PLAN-7 is S, U-3-4 depends on them, and Hermes reads them (README decision «Логику просьб целиком ведёт Hermes»). The table is tiny.
*   ***Proposed Edit:*** Covered by [3] and [9]. Mark F11 «после выпуска» in TECH_STORIES (next document).

---

## Nits

### [25] Data model tables are asymmetric; `food_recipes` row is too dense — Nit
*   **Merged:** structural-1-8 (rest), readiness-1-16 (index expression)
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** Make the partial index `WHERE canonical_id IS NULL`. Split the `food_recipes` fields into groups. The asymmetric purpose column is DECLINED.

### [26] Document ends without an open-questions or results section — Nit
*   **Merged:** structural-1-9, readiness-1-16 («Результаты F0»), design-1-N3
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:*** End with «Открытые вопросы и результаты прототипов» (with the F0-1 placeholder).

### [27] Remaining small notes — Nit
*   **Merged:** design-1-N6, design-1-N7, zoom-1-14 (hard-coded date), readiness-1-16 (`week` semantics), codebase-1-N2, codebase-1-N4
*   ***AI Suggestion:*** PROPOSE FIX
*   ***Proposed Edit:***
    *   `week` is the Monday date in the space's time zone, without a hard-coded example.
    *   Add `internal/features/food/agent` (the OpenAI-compatible client) to the package tree.
    *   Mention `web/src/features/registry.ts`.
    *   The N-2 list is stored in `food_known_dishes` (see [9]).

---

## Summary

| Category | Count | Items |
|---|---|---|
| PROPOSE FIX | 23 | 1–3, 5, 7–27 (minus the escalations) |
| ESCALATE | 2 | [4] SSE vs polling, [6] bot voice in v1 |
| CONTEST | partial in 2 | [7] full DDL/OpenAPI in the design; [24] comments |
| DECLINE | 1 part | [25] asymmetric purpose column |

## Resolution (round 1)

*   **PROPOSE FIX (23):** applied.
*   **ESCALATE [4]:** first resolved as polling; then the user decided (13.12.2026): SSE from the first release, with a full snapshot as the first message of every connection to prevent desync. NOTIFY carries ids only, `change` re-reads the row, subscribe-then-snapshot ordering, `resync` on lost LISTEN. No event journal.
*   **ESCALATE [6]:** bot voice messages postponed past the first release (FR-VOICE-2 → L, U-6-5 → L, F9-5 narrowed to links and buttons).
*   **CONTEST (partial) [7], [24]:** settled. Full DDL and OpenAPI schemas go into each story per AGENTS.md; keys, constraints and JSONB shapes are now in DESIGN.md. Plan comments stay (FR-PLAN-10).
*   **DECLINE [25] part:** settled, asymmetric purpose column not added.
