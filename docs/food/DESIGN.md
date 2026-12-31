# «Покушать» — устройство

Как модуль устроен внутри. Требования (FR-…, NFR-…) — в
[`REQUIREMENTS.md`](REQUIREMENTS.md), стори реализации (F…) — в
[`TECH_STORIES.md`](TECH_STORIES.md), нетехнические задачи (N-…) и
пользовательские стори (U-…) — в [`USER_STORIES.md`](USER_STORIES.md),
источники данных — в [`SOURCES.md`](SOURCES.md), термины — в словаре
[`README.md`](README.md#словарь). Общие правила Cublyverse — в
[`../ARCHITECTURE.md`](../ARCHITECTURE.md) и [`../../AGENTS.md`](../../AGENTS.md).

Этот документ задаёт имена таблиц, ключи, операции, инструменты и правила.
Точные схемы запросов и ответов, полный DDL, список файлов и тесты пишутся в
каждой стори (`api/openapi.yaml` первым, как требует `AGENTS.md`). При
расхождении действует этот документ, пока стори не изменит его явно.
Числовые константы (веса, пороги, интервалы) здесь — начальные значения;
их хозяин — названный рядом файл кода, и при изменении константы документ
правится в том же PR.

## 0. Задача и границы

### Проблема

Каждый день семье нужно решить, что приготовить, проверить, что есть дома, и
купить недостающее. Это отнимает время и чаще всего заканчивается одними и
теми же блюдами. Готовые приложения либо на английском и с чужой кухней, либо
без общего плана на семью и без голоса.

### Цели

- За минуту получить неделю знакомых блюд (русская, казахская, европейская и
  близкие кухни) с учётом посуды, времени, аллергий и вкусов каждого.
- Из плана и «Дома» сразу получить список покупок, общий для семьи.
- Готовить по шагам, видя количества в самом шаге, с не гаснущим экраном.
- Голосом менять план и списки; изменения агента — только после
  подтверждения человеком.
- Масштаб: 2–4 участника в пространстве, один-два устройства на человека;
  каталог около 156 тыс. рецептов (датасеты Hugging Face), подбор — по нескольким тысячам лучших.

### Не цели первого выпуска

| Что | Почему |
|---|---|
| Импорт по ссылке и обход сайтов (eda.ru, food.ru) | Решение владельца 13.12.2026 (N-1): в каталог идут только подготовленные датасеты; сайты не трогаем. Описано в §3 как «после выпуска» (F2-2, F2-3, F3-5, F9-7). |
| Прямые изменения через MCP (`food:write`) | Ни одному клиенту не нужны; обходят подтверждение (§7). |
| Обучение подбора на оценках (F11) | Сначала нужны оценки реальной семьи. |
| Пороги ярлыков в настройках | Фиксированных порогов достаточно (FR-SET-5). |
| Превью и дисковый кэш фото | Нет в `imageproxy`; отдельная работа после выпуска (§12). |
| Цели по калориям и нутриентам | Достаточно ярлыков (решение в README). |
| Члены семьи без учётной записи (ребёнок) | Предпочтения и аллергии хранятся у участника пространства; профили без входа — после выпуска. |

Полная постановка — в [`README.md`](README.md#цель-и-границы).

## 1. Место в Cublyverse

```text
WebApp (экраны food)    бот (кнопки)           MCP /mcp (food_*)        Hermes / LLM
        │                       │                     │                         ▲
  internal/httpapi        internal/bot          internal/mcpserver              │ OpenAI-совместимые
        └───────────┬───────────┴─────────────────────┘                         │ /v1/chat/completions
                    │                                                           │ /v1/audio/transcriptions
          internal/features/food ───────────────────── agent/ (клиент) ─────────┘
          ├── service.go        план, рецепты, продукты, покупки, предложения
          ├── feature.go, mcp.go, bot.go, jobs.go, stream.go (хаб SSE, LISTEN)
          ├── suggest/          подбор недели (чистые функции, weights.go)
          ├── shopping/         расчёт «Купить» при чтении (чистые функции)
          ├── units/            единицы, округление, масштабирование
          ├── importer/         povarenok (parquet); после выпуска: eda (CSV), сайты, URL
          ├── nutrition/        справочник, аллергены, клетчатка, ярлыки
          ├── agent/            клиент STT и LLM, проверка ops
          ├── seed/data/        справочники и словари для `food seed` (N-2, N-3, N-9); пакет `seed` читает CSV, проверяет коды и вставляет строки
          └── testdata/         синтетические фикстуры источников для тестов (страниц сайтов нет, N-1)
                    │
             internal/store (sqlc) → PostgreSQL
```

Модуль следует «Складу» (`internal/features/craft`) там, где совпадают задачи:
общий каталог — строки с `workspace_id IS NULL`, их пишут только импортёры;
MCP-инструменты с аргументом `space`, свой `Service.ResolveSpace` поверх
`workspace.Service.Resolve(ctx, user, AppFood, ref)` и проверка областей через
`mcpserver.RequireScope`, как `access()` в `craft/mcp.go`. Прецеденты для
импорта — команда `cublyverse catalog` (`cmd/cublyverse/catalog.go`) и журнал
`craft_catalog_sync_runs`; нормализация текста для поиска — функция
`craft_search_text` (`00020_search_text.sql`: нижний регистр, «ё» → «е»).

### Изменения в существующем коде

| Где | Что |
|---|---|
| `internal/workspace/workspace.go` | `AppFood = "food"` в `ValidApp`. Методы модуля вызывают `RequireApp(ctx, user, ws, AppFood)`, а не `Require`: иначе id склада прошёл бы как пространство еды. `OnCreate` для food ничего не обязан создавать: отсутствующие строки настроек читаются как значения по умолчанию (§2). Новый реестр рядом с `hooks`: `OnMemberRemoved(app string, fn func(ctx context.Context, q *db.Queries, ws, user pgtype.UUID) error)`. `RemoveMember` сохраняет `Workspace` из `Require`, чтобы знать `app`, и вызывает хук внутри своего `InTx`. `Delete` переписывается на `InTx`: читает пространство и участников, вызывает хук для каждого, затем удаляет. Food в хуке делает `pg_notify` (§6). |
| новая миграция `00024_food_app.sql` | `ALTER TABLE workspaces DROP CONSTRAINT workspaces_app_check`, затем `ADD CONSTRAINT … CHECK (app IN ('warehouse','reminders','food'))`. Down сначала удаляет пространства `food`, затем возвращает прежнее ограничение (только для разработки, как остальные Down в `docs/DATABASE.md`). |
| `api/openapi.yaml` | `food` в `SpaceApp`; `food:read`, `food:propose` в `APITokenScope`; новый необязательный объект `features` в `Me` с полями `food_voice` и `livekit_voice`; общий ответ `Conflict` (409) со схемой `{code, message, current?}` рядом с существующими встроенными 409; операции модуля (§10). Операции `foodStream`, `foodVoice` и `foodVoiceStream` исключены из strict-кодогенерации. |
| `api/oapi-codegen.yaml` | `output-options.exclude-operation-ids: [foodStream, foodVoice]` рядом с существующим `skip-prune`. |
| `internal/httpapi/server.go` | Интерфейс `FoodService` в `Deps`; адреса фото — через существующий `Deps.Images.URL()`; `food_stream.go` и `food_voice.go` регистрируются на `apiMux` до `gen.Handler`, то есть внутри `sessionMiddleware`. Внутренний мост LiveKit-воркера (`food_voice_internal.go`: `POST /internal/food/voice/{turn,resolve,close}`) регистрируется на корневом `mux` вне `/api/v1` и аутентифицируется одноразовым токеном диалога, а не пользовательской сессией. |
| `internal/httpapi/session.go` | Без изменений: `patPermission` уже закрывает для PAT все незаписанные пути. Добавить тест, что маршруты food с PAT получают 403. |
| `internal/auth/tokens.go` | `ScopeFoodRead`, `ScopeFoodPropose` с описаниями и текстом согласия. |
| `internal/mcpserver/tools_spaces.go` | Все три строки, перечисляющие приложения (описание `spaces_list`, `jsonschema` поля `app`, текст ошибки), знают `food`. |
| `internal/bot/router.go` | **Сделано (F9-8):** `Router.Message(handler)` — цепочка обработчиков сообщений без команды перед `Fallback` (голосовые сообщения «Покушать»). После выпуска (F9-7) туда же добавится обработчик ссылок на рецепты: он берёт сообщение со ссылкой, иначе срабатывает обычный ответ. |
| `unibot/types.go`, `unibot/platform/telegram/adapter.go`, `unibot/platform/matrix/adapter.go` | **Сделано (F9-8):** `IncomingMessage.Audio` — транспорт скачивает голосовые/аудио (Telegram `voice`/`audio` через `getFile`, Matrix `m.audio`/аудио `m.file` с расшифровкой `EncryptedFile`), лимит `MaxIncomingAudioBytes` (2 МБ), больше — `TooLarge`; аудио-сообщение не разбирается как команда. |
| `internal/store/store.go` | `InTxOptions(ctx, pgx.TxOptions, fn)` для транзакции `REPEATABLE READ`. |
| `internal/imageproxy/imageproxy.go` → новый `internal/netguard` | **После выпуска (F3-5), нужен только импорту по ссылке.** Из imageproxy выносятся: `netguard.WebURL(raw string) (*url.URL, error)` (бывший `webAddress`: схема, пустой хост, userinfo), `netguard.Control(ports ...int)` (бывшие `publicOnly`, `public`, `reserved`) и `netguard.CheckRedirect(max int)`. imageproxy оставляет свой лимит 5 редиректов, порты 80/443, `Transport` без прокси окружения и параметр `control` у `newProxy` для тестов; тест `publicOnly` переезжает в `netguard`. Импорт по ссылке: те же порты, 3 редиректа. |
| `internal/config` | Переменные из §8. |
| `internal/app/app.go` | Сборка сервиса food, регистрация задач, передача общей очереди сообщений `outbox`. |
| `cmd/cublyverse` | Подкоманды `food import run <source>`, `food import status`, `food source disable|enable <code>`, `food seed`, `food ingredients drafts|approve <id>|resolve --limit N`. |
| `web/src/features/workspaces/apps.ts`, `SpaceBar.tsx`, `WorkspaceDialogs.tsx` | Запись для `food`; у food нет шаблона пространства. |
| `web/src/features/tokens/tokens.ts` (и фикстуры тестов) | Области `food:read`, `food:propose` в диалоге токена. |
| `web/src/features/registry.ts` | Регистрация фичи `food`. |
| `web/package.json`, `Makefile` | `size-limit` и цель `web-size` в `make check` (нового в проекте). |
| `AGENTS.md` | «`workspace.Service.Require`» → «`RequireApp`». |
| `.env.example` | Переменные `FOOD_*` без комментария (`check-docs` ищет `^VAR=`). |
| документация | `docs/DATABASE.md` (и устаревшая строка «следующая миграция — 00018»), `docs/API.md`, `docs/DEPLOY.md`, `docs/DEVELOPMENT.md` (новая цель `web-size`: `check-docs` требует упоминания каждой цели), `.env.example`, `docs/FEATURES.md`, `docs/USER_GUIDE.md`, `docs/README.md`. `docs/MCP.md` не правится руками — перегенерируется `make gen-docs`. |

Генерируются `make gen`, руками не правятся: `internal/httpapi/gen`,
`internal/store/db`, `web/src/api/schema.d.ts`.

Новые пакеты и файлы — `internal/features/food/**` (состав по §1),
миграции `00024_food_app.sql` и далее, `internal/store/queries/food_*.sql`,
`web/src/features/food/**`, `skills/meal-planner/SKILL.md`. Точный список
файлов — в каждой стори.

Новые зависимости:

- Go: `github.com/parquet-go/parquet-go` (только команда импорта povarenok);
  CSV датасета eda.ru (после выпуска, F2-11) — `encoding/csv` из стандартной библиотеки.
  После выпуска, для обхода сайтов и импорта по ссылке: `golang.org/x/net/html`
  становится прямой зависимостью (разбор страниц); sitemap — `encoding/xml`;
  robots.txt — `github.com/temoto/robotstxt` (группы агентов, шаблоны, `Crawl-delay`).
- PostgreSQL: `pg_trgm`. С PostgreSQL 13 расширение доверенное, его создаёт
  роль с правом `CREATE` на базу; в `postgres:17` из compose и в
  testcontainers оно есть. Это первая миграция с `CREATE EXTENSION`.
- Web: `idb` (обёртка IndexedDB), `size-limit`, `livekit-client` (официальный клиент LiveKit для голосового листа, загружается лениво); для тестов — `fake-indexeddb`. Библиотеки для «Шефа» — после
  F0-1 (§7).

## 2. Модель данных

Префикс таблиц — `food_`. `id` — UUID, если не сказано иное. Каждая таблица
пространства ссылается на `workspaces(id) ON DELETE CASCADE`; `user_id` —
на `users(id)`: личные данные (`food_member_prefs`, `food_recipe_feedback`,
`food_presence`, `food_proposals`, `food_notifications_sent`,
`food_rate_events`) — `ON DELETE CASCADE`; поля авторства общих строк
(`updated_by`, `added_by`, `bought_by`, `food_plan_comments.user_id`) —
`NULL`-допустимые, `ON DELETE SET NULL`, как `created_by` в
`00010_workspaces.sql`: удаление пользователя не стирает общий план семьи.
Ссылки на рецепты: `food_plan_entries.recipe_id` — `NULL`-допустимый,
`ON DELETE SET NULL` (запись плана живёт на `title_snapshot`, `DELETE
/recipes/{rid}`); остальные (`food_recipe_feedback`, `food_favorites`,
ингредиенты, шаги, посуда рецепта) — `ON DELETE CASCADE`. Каталожные рецепты
физически не удаляются (у них есть `hidden_at`), рецепты пространства
удаляются вместе с ним.

### Каталог

| Таблица | Поля | Ключи и ограничения |
|---|---|---|
| `food_sources` | `code` (`eda`, `foodru`, `povarenok`, `url`, `manual`), `name`, `enabled`, `attribution` | PK `code`. В первом выпуске рецепты есть у `povarenok` и `manual`; `eda` заведён, но не используется (датасет — после выпуска); `foodru` и `url` заведены сидом заранее и ждут обхода и импорта по ссылке (после выпуска). |
| `food_recipes` | **источник:** `id`, `workspace_id NULL`, `source`, `source_id`, `source_url`, `source_lastmod`, `content_hash`, `imported_at`, `hidden_at` | Уникальный `(source, source_id, coalesce(workspace_id, '00000000-…'))`. `source_id`: id сайта; для `url` — sha256 нормализованного URL; для `manual` — UUID. |
| | **дубли и рейтинг:** `canonical_id NULL`, `dedupe_key`, `rating_value`, `rating_count`, `views`, `likes`, `rating_bayes` | `canonical_id → food_recipes(id)`, у главной версии `NULL`. |
| | **описание:** `title`, `description`, `cuisine`, `course[]`, `dish_type`, `protein_kind`, `servings`, `total_min`, `image_url NULL`, `extra_image_urls[]` | `cuisine` — код из `food_cuisines` (ниже). `dish_type` ∈ `soup`, `stew`, `main`, `side`, `salad`, `porridge`, `breakfast`, `bake`, `dessert`, `drink`, `snack` (закуски и бутерброды), `other`. `protein_kind` — как у ингредиента, по основному ингредиенту. |
| | **питание на порцию:** `kcal`, `protein`, `fat`, `carbs`, `fiber`, `fiber_partial`, `labels[]` | `labels` ⊂ {`fiber_high`, `low_fat`}. |
| | **аллергены:** `allergens[]`, `all_matched` | Вычисляются (§4, «Аллергены»); GIN-индекс по `allergens`. |
| | **поиск и разметка:** `search tsvector`, `steps_annotated_at` | `search` — generated из `title` (вес A) и `description` (вес B) после нормализации `craft_search_text`, конфигурация `russian`. |
| `food_recipe_ingredients` | `recipe_id`, `pos`, `group_name`, `ingredient_id NULL`, `raw`, `qty NULL`, `qty_max NULL`, `unit NULL`, `grams NULL`, `optional`, `is_main` | PK `(recipe_id, pos)`. `is_main` — основной ингредиент (§3). |
| `food_recipe_steps` | `recipe_id`, `pos`, `text`, `text_annotated NULL`, `refs jsonb`, `timers jsonb`, `image_url` | PK `(recipe_id, pos)`. |
| `food_recipe_equipment` | `recipe_id`, `equipment_code` | PK, FK на `food_equipment`. |
| `food_ingredients` | `id`, `name`, `synonyms[]`, `aisle`, `protein_kind`, `piece_grams NULL`, `ml_grams NULL`, `unit_grams` (jsonb, `{}` по умолчанию), `staple`, `spicy`, `kcal`, `protein`, `fat`, `carbs`, `fiber` (на 100 г), `allergens[]`, `fdc_id NULL`, `default_shelf_days NULL`, `suggest_qty NULL`, `suggest_unit NULL`, `status`, `recipe_count` | `status` ∈ `approved`, `draft`: справочник из `food seed` целиком `approved` (владелец проверил его; неуверенность насчёт `fdc_id` — заметка в `docs/food/checks/N-9-review.md`), `draft` — только предложения LLM (F2-10), пока владелец не утвердит. `piece_grams` — вес штуки (также зубчика, дольки, вилка), `ml_grams` — граммов в 1 мл (для ложек, стакана, мл и л), `unit_grams` — вес одной единицы без собственного веса (`pinch`, `bunch`, `can`, `pack`, `packet`, `box`, `bottle`, `drop`, `sprig`, `clove`, `head`, `slice`), например `{"can": 185}`; в CSV — `can:185\|pinch:0.4`. Отдельный ключ `shop` — вес покупной «шт» (см. «Единица продукта по умолчанию»). `suggest_unit` — единица продукта по умолчанию (`kg`, `g`, `l`, `ml`, `pcs`), `suggest_qty` — быстрая порция в ней (`NULL` — порции нет, например у специй). У каждого `approved` продукта из сида единица задана и проверена по названию (см. «Единица продукта по умолчанию»). `allergens` ⊂ коды аллергенов (ниже). `protein_kind` ∈ `chicken`, `turkey`, `duck`, `goose`, `beef`, `pork`, `lamb`, `rabbit`, `game` (дичь), `fish`, `legume`, `dairy`, `egg`, `none`; мясо — первые девять. Индекс `pg_trgm` по `name` и `synonyms`. |
| `food_ingredient_unmatched` | `raw_norm`, `example_raw`, `seen_count`, `first_seen_at`, `resolved_ingredient_id NULL` | PK `raw_norm`. |
| `food_aisles` | `code`, `name`, `sort` | Коды: `produce`, `dairy`, `meat_fish`, `grocery`, `bread`, `frozen`, `other`. |
| `food_equipment` | `code`, `name`, `sort` | Коды: `stove`, `oven`, `microwave`, `multicooker`, `blender`, `mixer`, `kazan`, `grill`, `airfryer`, `pressure_cooker`, `steamer` (пароварка), `deep_fryer` (фритюрница), `food_processor` (кухонный комбайн), `wok` (вок), `bread_maker` (хлебопечка) (уточняет N-3). |
| `food_cuisines` | `code`, `name`, `familiar` | Коды: `russian`, `kazakh`, `uzbek`, `ukrainian`, `belarusian`, `georgian`, `caucasian`, `european`, `italian`, `asian`, `other`. Рубрики источников сводятся к ним при импорте. `other` (нет национального признака, около 80 % povarenok) нейтральна: не предлагается в опросе, не входит в `cuisines_prefer` и `cuisines_avoid`, подбор её не штрафует. |
| `food_known_dishes` | `dedupe_key`, `title`, `kind` | `kind` ∈ `liked`, `avoid`. Загружается `cublyverse food seed` из `seed/data/food_known_dishes.csv` (N-2: `title,kind`; пока пуст — данные владелец добавит позже). `dedupe_key` здесь — только лексемы названия; рецепт совпадает, если лексемы его названия содержат все лексемы ключа. |
| `food_import_runs` | `source`, `started_at`, `cursor jsonb`, `stats jsonb`, `finished_at` | PK `(source, started_at)`. |

**Аллергены** — закрытый список кодов (14 аллергенов ЕС): `gluten`,
`crustaceans`, `eggs`, `fish`, `peanuts`, `soy`, `milk`, `nuts`, `celery`,
`mustard`, `sesame`, `sulphites`, `lupin`, `molluscs`. Для каждого в
`nutrition/allergens.go` — основы русских слов и составные продукты, которые
его содержат («соевый соус», «майонез», «бульонный кубик», «панировочные
сухари»…). Тестовые векторы — `nutrition/testdata/allergens.json`.

Индексы каталога: GIN по `search`; `pg_trgm` по `title`; частичный
`(rating_bayes DESC, views DESC NULLS LAST, id) WHERE canonical_id IS NULL AND hidden_at IS NULL AND workspace_id IS NULL`;
`(workspace_id) WHERE workspace_id IS NOT NULL`;
`food_recipe_ingredients(ingredient_id)`.

### Пространство

| Таблица | Поля | Ключи и ограничения |
|---|---|---|
| `food_prefs` | `workspace_id`, `timezone`, `equipment[]`, `meals jsonb`, `servings`, `weekday_max_min`, `weekend_max_min`, `breakfast_max_min`, `fiber_goal_g NULL`, `planner_instructions`, `agent_planner`, `dinner_to_lunch`, `cuisines_prefer[]`, `cuisines_avoid[]`, `aisle_order[]`, `onboarded_at NULL`, `updated_at` | PK `workspace_id`. Общая часть опроса показывается, пока `onboarded_at` пуст; пройденный или пропущенный опрос его ставит. `agent_planner` — «ИИ-планировщик» (§4), по умолчанию `false`. `fiber_goal_g` — суточная цель по клетчатке, г (00043, проверка `> 0` или `NULL`); `NULL` — цели нет (§4). |
| `food_generation_jobs` | `id`, `workspace_id`, `user_id`, `week`, `mode`, `status`, `stage`, `progress`, `error NULL`, `agent_used`, `agent_rounds`, `created_at`, `updated_at` | Асинхронная генерация недели с настоящим прогрессом (§10). `status` ∈ `running`, `done`, `error`; частичный уникальный индекс — не больше одной `running` на пространство+неделю. Запись, которую никто не обновлял > 10 минут, при чтении помечается `error`. |
| `food_member_prefs` | `workspace_id`, `user_id`, `allergens[]`, `never_ingredients[]`, `dislike_ingredients[]`, `notes jsonb`, `notify jsonb`, `onboarded_at NULL`, `updated_at` | PK `(workspace_id, user_id)`. Личная часть опроса — пока `onboarded_at` пуст. |
| `food_recipe_feedback` | `workspace_id`, `recipe_id`, `user_id`, `stars NULL`, `never_suggest`, `reason NULL`, `note NULL`, `updated_at` | PK `(workspace_id, recipe_id, user_id)`. `stars` и `never_suggest` видны всем участникам, `reason` и `note` — только автору (FR-COLLAB-5). |
| `food_favorites` | `workspace_id`, `recipe_id`, `added_by`, `added_at` | PK `(workspace_id, recipe_id)`. |
| `food_plan_entries` | `id`, `workspace_id`, `day date`, `slot`, `recipe_id NULL`, `title_snapshot`, `servings`, `cook_mode`, `leftover_of NULL`, `status`, `version`, `alternatives jsonb`, `updated_by`, `updated_at` | Уникальный `(workspace_id, day, slot)`. `cook_mode` ∈ `cook`, `leftover`. `status` ∈ `planned`, `cooked`, `skipped`. `leftover_of → food_plan_entries(id) ON DELETE SET NULL`. `alternatives` (00047) — до двух id готовых запасных рецептов слота (§4); заменённое блюдо становится первым. |
| `food_plan_comments` | `id`, `workspace_id`, `day`, `slot NULL`, `user_id`, `text`, `created_at` | Индекс `(workspace_id, day)`. |
| `food_pantry_items` | `id`, `workspace_id`, `ingredient_id NULL`, `name`, `qty NULL`, `unit NULL`, `level`, `location`, `expires_on NULL`, `purchase_id NULL`, `unit_typed_at NULL`, `updated_by`, `updated_at` | `level` ∈ `have`, `low`, `out`. `location` ∈ `fridge`, `freezer`, `pantry`. `qty ≥ 0`. `unit_typed_at` (00066) — когда человек сам выбрал единицу строки; `NULL` — единицу посчитал сервер или взял из чека. `purchase_id → food_purchases ON DELETE SET NULL`. |
| `food_shopping_manual` | `id`, `workspace_id`, `ingredient_id NULL`, `name`, `qty NULL`, `unit NULL`, `added_by`, `origin`, `created_at`, `updated_at` | `origin` ∈ `manual`, `voice`, `agent`, `recipe` (`recipe` — строки кнопки «Добавить всё для рецептов», 00048). `qty ≥ 0`. Это и есть явный список «Купить» (§5); список один на пространство, `week` удалён миграцией 00051 (строки прежних недель сохранены и суммируются по продукту). |
| `food_shopping_overrides` | `workspace_id`, `product_key`, `qty NULL`, `unit NULL`, `hidden`, `updated_at` | PK `(workspace_id, product_key)` (00051; из прежних недель осталась последняя правка по продукту). `qty` заменяет итог строки, `hidden` скрывает её; явное добавление продукта очищает правку. |
| `food_shopping_widgets` | `id`, `workspace_id`, `user_id`, `platform`, `conversation_id`, `remote_message_id`, `created_at`, `updated_at` | Отправленные виджеты «Купить» в Telegram (00049, §5; `week` удалён в 00051): одна строка на сообщение с виджетом, `UNIQUE (platform, conversation_id, remote_message_id)`, индекс `(workspace_id, created_at)`. По ней запрос из виджета находит пространство и получателя; HTML в Telegram неизменен, состояние (`chat_data`) не хранится и пересобирается из единого списка. Уходит с пространством или пользователем; при выходе участника его строки удаляет хук членства, синхронизация дочищает оставшиеся. |
| `food_shopping_live_messages` | `id`, `workspace_id`, `user_id`, `platform`, `conversation_id`, `remote_message_id`, `created_at`, `updated_at` | Живые сообщения «Купить» в Telegram и Matrix (00050, §5; `week` удалён в 00051): одна строка на отправленную копию, `UNIQUE (platform, conversation_id, remote_message_id)`, индекс `(workspace_id, created_at)`. Текст не хранится и пересобирается из единого списка; по строкам синхронизация правит сообщения 24 часа после отправки. Уходит с пространством или пользователем; хук членства удаляет строки ушедшего. |
| `food_purchases` | `id`, `workspace_id`, `product_key`, `qty NULL`, `unit NULL`, `bought_by`, `bought_at` | Уникальный `(workspace_id, product_key)` (00051; из прежних недель осталась последняя покупка по продукту, ссылки «Дома» перенесены на неё). |
| `food_applied_ops` | `workspace_id`, `op_id`, `kind`, `applied_at` | PK `(workspace_id, op_id)`. `kind` — имя операции; тот же `op_id` с другой операцией → `409`. |
| `food_presence` | `workspace_id`, `user_id`, `last_seen` | PK `(workspace_id, user_id)`. |
| `food_proposals` | `id`, `workspace_id`, `user_id`, `source`, `screen NULL`, `transcript NULL`, `explanation`, `ops jsonb`, `memories jsonb`, `status`, `personal_status`, `error jsonb NULL`, `created_at`, `apply_until`, `purge_at`, `updated_at` | `source` ∈ `voice`, `mcp`. `screen` — `NULL` у MCP. `status` ∈ `pending`, `applied`, `rejected`, `expired`, `undone`. `personal_status` ∈ `none`, `pending`, `applied`, `dropped`, `undone` — личная часть (§7). `undo`, `undo_result` — что изменило применение и что вернула отмена (§7). |
| `food_recipe_imports` | `id`, `workspace_id`, `user_id`, `url`, `state`, `step`, `error`, `recipe_id NULL`, `created_at`, `updated_at` | Задание импорта рецепта по ссылке (00044). `state` ∈ `pending`, `running`, `awaiting_review`, `failed`, `done`; `step` ∈ `fetch`, `parse`, `photos`, `match`, `review`. Рецепт-заглушка создаётся сразу (`source_url` — ссылка), задание переживает рестарт: `pending` и протухшие `running` подбирает фоновый подбор. |
| `food_recipe_photos` | `id`, `workspace_id`, `recipe_id`, `kind`, `step_pos`, `data bytea`, `created_at` | Скачанные фото своих (импортированных) рецептов (00044): JPEG ≤1280 px и ≤300 КБ, главное (`step_pos` = −1) и по шагам; уникальный `(recipe_id, kind, step_pos)`. Отдаёт `GET …/food/recipe-photos/{pid}` по членству в пространстве. |
| `food_notifications_sent` | `workspace_id`, `user_id`, `kind`, `for_date` | PK все четыре поля. `kind` ∈ `weekly`, `morning`. `for_date` — местная дата отправки. |
| `food_rate_events` | `user_id`, `kind`, `at` | Индекс `(user_id, kind, at)`. `kind` ∈ `voice`, `import` (`import` — импорт по ссылке, после выпуска), `share` (минутный предел «Поделиться списком»). Строка пишется до вызова внешнего сервиса (для `share` — до отправки); задача удаляет строки старше суток. |

В списке «Купить» одна строка на `product_key`. Несводимые единицы лежат в
ней же (`more`: «225 г + 2 пучка»), части без количества поглощаются числами.
Явное добавление уже купленного продукта начинает строку заново: прежние части
и отметка удаляются, строка «Дома» остаётся.

`product_key` — `ing:<ingredient_id>` или `name:<нормализованное название>`.
`week` — дата понедельника в `food_prefs.timezone`. Сервер отвергает `week`,
который не понедельник (`400`).

### Значения по умолчанию

**Первое пространство.** Пространство «Покушать» создаётся только в WebApp:
вход в модуль без пространства открывает диалог создания (как у «Склада»,
без шаблона), затем онбординг. MCP и бот пространство не создают: `Resolve`
без него возвращает ошибку `workspace.Resolve` («Нет ни одного
пространства…»); сервис food заменяет её текстом «Создайте пространство
«Покушать» в приложении», бот отвечает им с кнопкой «Открыть». Автосоздание
`DefaultTx` для food не используется.

Строка `food_prefs` или `food_member_prefs` может отсутствовать (онбординг
не пройден). Чтение подставляет
значения по умолчанию, первая запись создаёт строку (`INSERT … ON CONFLICT DO UPDATE`).

| Поле | По умолчанию |
|---|---|
| `timezone` | пояс браузера первого, кто открыл модуль; до этого `Europe/Moscow` |
| `meals` | каждый день недели: `breakfast`, `lunch`, `dinner` |
| `servings` | `NULL` — текущее число участников пространства; число — заданное вручную |
| `weekday_max_min` / `weekend_max_min` | 45 / 90 |
| `breakfast_max_min` | 20 (отдельный лимит завтрака, будни и выходные одинаково; рецепты с неизвестным временем на завтрак не предлагаются, кроме избранных и любимых известных) |
| `fiber_goal_g` | `NULL` — цели по клетчатке нет; разовый баланс `fiber` при генерации без префа берёт `FiberRunGoalG = 30` г/день только для этого запуска |
| `agent_planner` | `false` («ИИ-планировщик» выключен) |
| `dinner_to_lunch` | `false` («ужин доедаем на обед» выключено, 00053) |
| `equipment` | `stove`, `oven`, `blender`, `mixer` |
| `aisle_order` | порядок `food_aisles.sort` |
| `cuisines_prefer` | все с `familiar = true` |
| `notify` | всё выключено |

### Единица продукта по умолчанию

Единица нужна, чтобы при выборе продукта не приходилось думать: молоко — в
литрах, масло сливочное — в граммах, яйца — штуками. Значения лежат в
`internal/features/food/seed/data/food_ingredients.csv` (`suggest_unit`,
`suggest_qty`) и выбраны по тому, как продукт продают и спрашивают: литры и
миллилитры — жидкости (миллилитры — то, что берут понемногу: уксус, соевый
соус, сливки), килограммы — весовое (овощи, фрукты, мясо, рыба, мука,
крупы), граммы — то, что берут сотнями граммов (масло, творог, сметана, сыр,
орехи, дрожжи, специи, зелень на развес), штуки — яйца, хлеб, лимоны,
авокадо, пучки зелени, банки. Тест сида падает, если у `approved` продукта
нет единицы или она не из пяти.

Продукт без пина (черновик LLM или добавленный позже) получает единицу из
весов, а если их нет — из отдела: `produce` и `meat_fish` — кг, `dairy`,
`grocery`, `frozen` — г, `bread` — шт, прочее — без единицы.

**Привычка пространства важнее.** Если пространство последним выбрало для
продукта другую из пяти единиц, отдаётся она. Учитывается последнее из:
ручная строка «Купить» (не `origin = recipe`: там граммы из рецепта), правка
итога строки, строка «Дома» с `unit_typed_at`. Единицы из чеков и
посчитанные сервером не учитываются. Отдельной таблицы нет (запрос
`ListFoodHouseholdUnits`).

**Число без единицы** («молоко 2», «яйца 10», `qty` без `unit` в
`POST /shopping/manual`, `POST /pantry`, `food_shopping_add`, `food_propose` и
`food_pantry_update`) берётся в единице продукта (`units.BareUnit`):

- кг и л: число от 50 — это граммы или миллилитры («фарш 500» → 500 г);
- г и мл: число меньше 10 — это упаковки («масло сливочное 1» → 1 шт,
  «сметана 2» → 2 шт), с 10 — граммы и миллилитры;
- привычка пространства не превращает малое число в граммы у продукта в кг, л
  или шт, а большое — в штуки у весового или жидкого продукта.

Явная единица всегда главнее; без числа нет и единицы; продукт не из
справочника остаётся как есть. Строка «Дома», посчитанная пачками, пучками и
т. п., свою единицу сохраняет.

**Покупная «шт».** Там, где то, что покупают штукой, не та штука, что считает
рецепт (головка чеснока, а не зубчик; пучок укропа, а не веточка; банка
маслин), `unit_grams` несёт ключ `shop` — вес одной «шт» в «Купить» и «Дома».
Рецепты его не читают: их «зубчик», «веточка» и голый счёт весят по-прежнему.
Без ключа «шт» весит `piece_grams`, а у продукта в г, мл или л — упаковку из
`unit_grams`. Если упаковка неизвестна, в `shop` записана его обычная порция
`suggest_qty` («сметана 2» — 600 г): дома она покрывает 200 г из рецепта. Счёт из рецепта, отправленный в
«Купить» (`origin = recipe`), у таких продуктов записывается в граммах («3
зубчика» → 15 г → 1 шт); «есть дома» и списание сравнивают в граммах (дома 1
головка покрывает 3 зубчика, списывается 0,3 шт).

### Формы JSONB

```text
food_prefs.meals          пример: { days: [["breakfast","lunch","dinner"], ["breakfast","lunch","dinner"], ["breakfast","lunch","dinner"], ["breakfast","lunch","dinner"], ["breakfast","lunch","dinner"], ["breakfast","dinner"], ["breakfast","dinner"]] }
                          ровно 7 списков, понедельник..воскресенье (позиционно); пустой список — выходной день.
                          В расписании только breakfast, lunch, dinner: snack генерация никогда не
                          планирует и не создаёт — перекус ставится вручную по запросу (кнопка дня
                          на экране недели, замены слота snack). Лимиты времени при этом остаются
                          будни/выходные: суббота и воскресенье живут по weekend_max_min.
food_member_prefs.notes   [{ id, text, recipe_id?, tags: ["fatty"|"long"|"spicy"|"ing:<id>"], source: "voice"|"ui"|"mcp", at }]
                          причина из списка в UI (FR-REC-6) пишется в feedback.reason и заметкой с тегом;
                          свободный текст — заметка без тегов, на подбор не влияет
food_member_prefs.notify  { weekly: bool, weekly_at: "sun 18:00", morning: bool, morning_at: "08:00" }
food_recipe_steps.refs    [{ ingredient_pos, share (0..1], span: [start, end) }]
food_recipe_steps.timers  [{ seconds, span: [start, end) }]
                          span — позиции в text_annotated в кодовых точках Unicode
                          (Go: []rune, JS: Array.from)
food_proposals.ops        [Op]          см. §7
food_proposals.memories   [{ text, tags }]
food_proposals.error      { code, op_index?, reason }
food_import_runs.cursor   parquet и CSV: { row }; sitemap (после выпуска): { file, pos }
food_import_runs.stats    { seen, upserted, unchanged, failed, last_error? }
```

### Сканирование чеков (FR-PANTRY-7)

Кнопка сканирования живёт в оболочке экрана еды: компактный круглый FAB со
штрихкодом прямо над микрофоном голоса (в том же углу, на тех же экранах,
включая просмотр рецепта; не в настройках и онбординге). Она не зависит от
флага `food_voice`, прячется вместе с микрофоном при прокрутке вниз и без
сети неактивна. Шторка открывается с любой вкладки, а добавление идёт через
`useApplyFoodReceipt`, который сбрасывает кэш запросов еды, поэтому «Дома»
обновляется сразу.

Клиент сканирует QR фискального чека (камера через `BarcodeDetector`, иначе
лениво загружаемый `jsQR`, плюс фото и ручная вставка строки) и отправляет
сырой текст QR на `POST /pantry/receipt/parse`. Фото разбирается в несколько
проходов: целиком, затем центральные кропы 90–50 % при 512–767 px, с переводом
в оттенки серого и повышением резкости — на типичном фото QR мелкий и
перекошенный, и один проход по целой картинке его не находит. Камера пробует
кадр до 960 px и по очереди кропы с фильтрами; `BarcodeDetector` всегда
пробуется первым. Сервер разбирает строку без API-токенов:

- РФ (`t=..., s=..., fn=..., i=..., fp=...`): пробует публичные порталы
  «Первый ОФД» (`consumer.1-ofd.ru/api/tickets/find-ticket` →
  `/api/tickets/ticket/{uid}`) и OFD.ru
  (`check.ofd.ru/api/document/v2/unauthorized/checkReceipt` →
  `/rec/{fn}/{i}/{fp}`); берёт первый, который знает чек.
- КЗ: ссылка на `consumer.oofd.kz` (JSON `tickets/get-by-url`), `ofd1.kz`
  (HTML `t?…&fragment=1`) или Wipon (`app.kassa.wipon.kz/consumer?f&i&s&t` →
  `api.kassa.wipon.kz/api/v1/consumer`, JSON с HTML-таблицей чека в `data.check`).
  `consumer.oofd.kz` отдаёт неполную цепочку TLS-сертификата (нет промежуточного),
  поэтому запросы к `oofd.kz` и `ofd1.kz` идут без проверки сертификата: там
  только публичные данные чека, логины и токены не отправляются. Российские
  порталы и `api.kassa.wipon.kz` (у него полная цепочка) остаются со строгим TLS.
  Номера Wipon передаются как есть, с ведущими нулями (`i=00647400178874`).
  Из HTML-таблицы Wipon берутся магазин (`Магазин: …`), дата в виде
  `13.12.2026 17:26`, нумерованные строки товаров со следующей строкой
  «количество единица × цена» и итоговая сумма; строки NTIN/XTIN, разделители и
  подвал игнорируются. Суммы Wipon уже в тенге с десятичной запятой.

Каждая строка чека очищается от штрихкода, сопоставляется со справочником:
сначала всё название, затем ведущие группы слов — так «Молоко 3.2% 1л» и
«Картофель молодой 1 кг» дают канонические «Молоко»/«Картофель», а не
бренд. Строки, не прошедшие словарь или попавшие под стоп-слова не для
готовки (конфеты, шоколад, напитки, вода и её словоформы, бытовая химия, корм,
сигареты, «зубная паста», «щётка» и т. п.), отбрасываются и считаются в
`skipped`. Количество:
единица провайдера, иначе из упаковки в названии при штучной покупке
(«1л» → 1 л), иначе дробное количество → кг, иначе шт.

Когда подключён ИИ-профиль еды (`FOOD_ENRICH_MODEL`), разобранные строки
дополнительно перепроверяет нейромодель: она получает пронумерованные сырые
строки с количеством и детерминированным предположением справочника и
возвращает по одному решению на строку — каноническое название базового
продукта или пропуск. Это именно проверка, а не замена правил: сервер сам
разрешает предложенное название по утверждённому справочнику и заново применяет
стоп-слова (вода, сладости, бытовая химия не могут вернуться), а количество и
единицы всегда берутся из строки чека. Невалидный ответ (не JSON, нет решения по
каждой строке, ни одна строка не разрешилась) или упавший/не уложившийся во
время вызов модели — берётся детерминированный результат, скан не падает. На
чек — один вызов, промпт ограничен 60 строками чека, Hermes-сессия вызова
удаляется. Строки чека уходят в профиль агента еды, но не логируются.

`POST /pantry/receipt/apply` после подтверждения человеком добавляет
отмеченные строки в «Дома». Для того же `ingredient_id` в том же месте
количество суммируется (одинаковые единицы или перевод в граммы), иначе
строка обновляется новым количеством; новая строка получает место и
срок хранения по продукту.

### Номер версии

`version` есть только у `food_plan_entries`. Настройки меняются `PATCH` по
полям (последняя запись побеждает для каждого поля). Остальное — операциями
без версии (§6).

## 3. Импорт каталога

```text
файл датасета ─► прочитать ─► нормализовать ─► посчитать ─► склеить ─► ранжировать
  parquet        строка       ингредиенты →    клетчатка,   dedupe_key  rating_bayes
 (Hugging Face)                справочник,      ярлыки,
                               qty/unit/grams   посуда, тип
```

В первом выпуске каталог — только подготовленные датасеты Hugging Face
(решение владельца 13.12.2026, N-1): сайты не обходятся, страницы сайтов в
репозиторий не кладутся. Цифры по источникам — в [`SOURCES.md`](SOURCES.md):

- **povarenok** — parquet `d0rj/povarenok_recipes_detail` (154 158 рецептов) и
  лайки из `dim/povarenok` по URL. Сайт отвечает 403 запросам без браузерного
  User-Agent, но 200 — с ним (тот же, что посылает `imageproxy` при показе), а
  robots.txt, прочитанный с браузерным User-Agent, разрешает пути картинок
  (`/images/`, `/data/cache/`; общий `Allow: /`), поэтому фото берём из
  датасета, а сайт не обходим: импорт хранит главное фото (`image_url`,
  только https-адреса хоста povarenok.ru, остальное — `NULL`) и фото шагов.
  Фото сопоставляются сырым шагам по индексу ДО чистки (`importer/map.go`,
  `alignSteps`): у шага-прощания («Приятного аппетита!») фото уходит в
  дополнительные фото статьи (`extra_image_urls`), пустой шаг с годным фото
  сохраняется как фото-шаг (пустой текст), иначе отбрасывается, а фото
  дальше последнего сырого шага — тоже в дополнительные (без точных
  повторов). Рецепт без текстовых шагов остаётся `no_steps`, даже если
  фото-шаги есть. Раньше фото брались только при точном совпадении числа
  фото и очищенных шагов, и несовпадение (шаг-прощание, фото-шаг) лишало
  фото все шаги рецепта.
  Показ идёт через `imageproxy` подписанным адресом; рецептов без фото
  меньшинство — там WebApp показывает заглушку `food/placeholder.svg`.
- **eda (после выпуска, F2-11)** — CSV `marlatara/ru_recipes_dataset` (около 2,3 тыс. рецептов eda.ru
  с граммами; одна выгрузка, лицензия `unknown`, доступ по запросу — N-12).
  Решение владельца 13.12.2026: из первого выпуска убран, датасет закрыт. Источник `eda` уже
  есть в `food_sources`. Описание ниже оставлено на будущее.
- **После выпуска** (L, стори остаются в `TECH_STORIES.md`): обход eda.ru
  (sitemap `map_RecipePagesGroup_https_{0,1}`, 57 819 URL) и food.ru (sitemap
  `recipes-*.xml`, около 167 тыс. URL) с разбором JSON-LD `Recipe` (F2-2,
  F2-3) и импорт рецепта по ссылке пользователя (F3-5, F9-7). Они возможны,
  только если правообладатели письменно разрешат обход (SOURCES.md, N-1);
  описание ниже помечено «после выпуска».

**Датасет eda: поля и маппинг (после выпуска, F2-11).** Карточка датасета на Hugging Face закрыта
(`gated: manual`), поэтому имена колонок первой версии записаны по смыслу
(файл называется `recipes_eda_gramms_with_translit_texts_2306_shape.csv`:
ингредиенты в граммах и транслитерированные тексты). Первый шаг F2-11 — прочитать
заголовок CSV и свести таблицу с реальными именами в `SOURCES.md`; правило —
как у povarenok: что не нужно, не читается.

| Поле датасета (по смыслу) | Колонка DESIGN §2 | Как |
|---|---|---|
| ссылка на рецепт eda.ru | `food_recipes.source_url`; `source_id` — slug или число из пути | `source = 'eda'`; нет ссылки — `source_id` = sha256 нормализованного названия, `source_url = NULL` |
| название | `title` | как есть |
| описание | `description` | как есть |
| рубрики и теги | `course[]`, `dish_type`, `cuisine` | словарь рубрик → тип блюда и кухня (`seed/data`, N-9); неизвестная кухня — `other` |
| время приготовления | `total_min` | минуты; нет — `NULL` |
| порции | `servings` | целое; нет — значение по умолчанию пространства (`food_prefs.servings`) |
| ингредиенты с количеством в граммах | `food_recipe_ingredients.raw`, `qty`, `unit`, `grams`, `optional` | `raw` = название + количество; граммы из датасета пишутся в `grams` сразу, без `piece_grams`; «по вкусу» → `optional`, `qty = NULL`; разбор — `units` (§13) |
| шаги | `food_recipe_steps.text` по `pos` | пустые и служебные шаги убираются |
| КБЖУ | `kcal`, `protein`, `fat`, `carbs` (на порцию) | если в датасете есть; та же проверка правдоподобия, что у povarenok (порция свыше 2 500 ккал отбрасывается); нет — считается по ингредиентам |
| оценка и число голосов | `rating_value`, `rating_count` | если есть; нет — `rating_count = NULL`, рейтинг рецепта равен средней оценке источника (§3, «Общий рейтинг») |
| транслитерированные тексты | не используются | копии русских полей латиницей |
| фото | не используется | `image_url = NULL`, пока в датасете нет адресов |
| — | `fiber`, `fiber_partial`, `allergens`, `labels` | в датасете нет, считаются при нормализации импорта |

Один и тот же рецепт из `povarenok` и `eda` склеивается при нормализации
импорта (дубли, F2-6); главной становится версия с лучшим рейтингом среди
`all_matched`.

**Как запускается.** Отличие от «Склада»: там `CatalogSyncJob` раз в неделю
синхронизирует небольшие официальные каталоги, а здесь первичная загрузка
большая (154 тыс. рецептов povarenok). Поэтому:

- загрузка — разовая команда `cublyverse food import run <source> --file …`
  (`povarenok`, `eda`; по образцу `cublyverse catalog`); файлы датасетов
  владелец скачивает сам, команда сеть не трогает; прогресс —
  `cublyverse food import status`. Повторная загрузка тех же файлов ничего не
  меняет (upsert по `(source, source_id)`);
- команда держит одно соединение из пула (`pool.Acquire`) на весь импорт и
  берёт на нём `pg_try_advisory_lock(hashtext('food_import_' || source))`:
  на нескольких репликах источник грузит только одна, а при падении процесса
  соединение закрывается и блокировка снимается. Её же берут фоновые задачи
  каталога под блокировкой (`FOOD_IMPORT_SYNC`, разбор неопознанных
  ингредиентов);
- нормализация до записи (требование владельца): импорт идёт двумя
  потоковыми проходами по parquet-файлам и держит в памяти только одну
  компактную запись на рецепт (povarenok — около 154 тыс. строк, порядка
  120 тыс. рецептов) и одну пачку нормализованных рецептов (`-batch`,
  по умолчанию 500). Первый проход (просмотр) читает только то, что нужно
  кросс-рецептурной логике, — источник, рейтинг, просмотры, совпадения
  ингредиентов для ключа дублей — и считает в памяти среднюю оценку
  источника, ключи дублей и выбор главных версий поверх объединённого
  множества новых (компактных) и уже хранящихся рецептов. Второй проход
  нормализует каждый рецепт полностью, подставляет готовые `rating_bayes`
  и `canonical_id` и пишет пачки в транзакциях в готовом виде. Никаких
  проходов UPDATE/пересчёта по уже записанным строкам нет: хранящаяся
  строка финализируется до записи; ids новых рецептов назначаются
  детерминированно в первом проходе, поэтому повторные прогоны по тем же
  данным дают те же строки;
- курсор — `food_import_runs.cursor` (`{row, total}`) показывает прогресс
  прогона. Каждый прогон читает датасет целиком с первой строки, продолжения
  с места нет: вместо него — идемпотентность по `content_hash`. Прерванный
  прогон (Ctrl-C, сбой) следующий запуск закрывает с пометкой и проходит
  заново, ничего не дублируя;
- `content_hash` считается от финализированных значений записи (включая
  сопоставление, признаки, аллергию, рейтинг и дубли): не изменился — запись
  не трогаем, и повторный прогон тех же файлов ничего не переписывает;
  изменился (новая версия датасета или словарей) — обновляем запись и
  переписываем её шаги;
- **сохранение разметки шагов при переимпорте:** `content_hash` меняется и
  от полей, не относящихся к шагам (просмотры, лайки, фото), а шаги при
  обновлении удаляются и вставляются заново, поэтому разметку нельзя терять
  вместе со старыми строками. Перед перезаписью импортёр читает текущие
  шаги и метку `steps_annotated_at` изменённых рецептов пачки
  (`FoodImportStepMarkupRows`, `FoodImportRecipeStamps`) и переносит
  `text_annotated`, `refs` и `timers` на новый шаг, когда позиция и текст
  совпадают в точности (фото-шаг с пустым текстом — только если прежний
  текст тоже пуст; разметки у него нет, это безвредно). Шаг с изменившимся
  текстом разметку теряет. Метка сохраняется только если рецепт был
  размечен раньше и каждый новый текстовый шаг перенёс непустой
  `text_annotated` (`FoodUpdateFullRecipe`, параметр `keep_annotated`:
  `CASE WHEN keep_annotated THEN steps_annotated_at ELSE NULL END`);
  иначе метка сбрасывается, и рецепт размечается заново при следующем
  срабатывании разметки. Следствия: переимпорт, меняющий только
  просмотры/лайки/фото при тех же текстах шагов, разметку и метку
  сохраняет — те же тексты повторно не размечаются; если размечен, но
  изменился один шаг, метка сбрасывается целиком (переразмечается весь
  рецепт), хотя неизменённые шаги свои поля разметки пока сохраняют —
  рендер с ними остаётся валидным, потому что их тексты те же; если метки
  нет, а разметка у отдельных шагов есть (частичное состояние), поля
  переносятся по шагам как обычно, но метка не восстанавливается. У
  собственных рецептов пространства семантика прежняя и не зависит от
  импортёра: правка текста сбрасывает разметку и метку
  (`UpdateFoodOwnRecipe`, `FoodClearStepMarkup`);
- словари поменялись (`food seed`, `food ingredients approve <id>`) — нужно
  перезапустить `food import run` с теми же файлами: строки, чьи
  финализированные значения изменились, перепишутся в готовом виде,
  остальные пропускаются по хешу. Отдельной команды пересчёта уже
  загруженного каталога нет (`food recompute` удалён);
- `cublyverse food source disable <code>` ставит `hidden_at` всем рецептам
  источника и `enabled = false`, затем заново выбирает главные версии
  (выбор считается в Go по хранящимся строкам — действие владельца, а не
  этап импорта): главной становится лучшая версия из включённых источников. `food source enable
  <code>` снимает `hidden_at` и тоже пересчитывает группы. Планы и оценки не
  ломаются: записи плана хранят `title_snapshot`, скрытый рецепт открывается
  со строкой «источник отключён».

**Обход сайтов (после выпуска, F2-3).** Только если правообладатели письменно
разрешили (N-1). Обход берёт ту же блокировку источника и тот же курсор
(`{ file, pos }`); фоновое обновление раз в сутки проходит sitemap и
скачивает страницы, у которых `lastmod` новее `source_lastmod`, при
`FOOD_IMPORT_SYNC=1`. Обход соблюдает robots.txt, задержку
`FOOD_IMPORT_DELAY`, повторяет с отступом на 429 и 5xx, останавливает
источник на 403 или если из последних 100 страниц больше 20 не разобрались
(поменялась разметка). robots.txt недоступен (5xx, тайм-аут) — источник не
обходится; 4xx — разрешено всё; `FOOD_IMPORT_DELAY` меньше 2 с — ошибка
конфигурации при старте. `content_hash` считается от нормализованного JSON-LD.

**Импорт по ссылке (после выпуска, F3-5, F9-7)** (`POST /recipes/import`, бот,
U-2-7). Ссылку даёт пользователь, поэтому:

- только `http` и `https`; адрес и каждый редирект (не больше 3) проверяются
  той же проверкой публичного адреса, что в `internal/imageproxy`;
- тайм-аут 10 с, не больше 2 МБ, только `text/html`;
- 30 попыток в час на пользователя (`food_rate_events`, `kind = import`);
- robots.txt не проверяется (один запрос по действию человека, как браузер);
- нет JSON-LD `Recipe` → ошибка `no_recipe`, ничего не сохраняется;
- повторный импорт того же URL обновляет рецепт пространства (тот же
  `source_id`).

**Разбор ингредиентов.** Сначала правила `units` (число, дробь, диапазон,
единица из словаря, «по вкусу»), затем сопоставление с `food_ingredients` со
статусом `approved`: синонимы, затем `pg_trgm` со сходством ≥ 0,5 (при 0,4 «масло чесночное» склеивалось с «маслом сливочным», «перец красный» с «перцем чёрным»: для аллергенов это опасные ошибки).
`grams` считается после сопоставления: масса — как есть, объём, ложки и стакан — через `ml_grams`, штуки, зубчики, дольки и вилки — через `piece_grams`; для единиц без собственного веса (щепотка, пучок, банка, упаковка, пачка, пакетик, бутылка, капля, веточка) берётся `unit_grams` продукта, иначе типичный вес единицы из `units.DefaultGrams` (щепотка 0,4 г, веточка 3 г, пучок 30 г, пакетик 10 г, пачка и упаковка 200 г, банка 350 г, бутылка 500 г, капля 0,05 г); вес штуки для этих единиц не берётся. Строка неопознанного продукта граммов не получает.
Неопознанные строки копятся в `food_ingredient_unmatched`. Раз в сутки
задача `food.resolve` (под advisory lock, только при `FOOD_IMPORT_SYNC=1` —
в первом выпуске только она читает эту переменную) отдаёт LLM
(`FOOD_ENRICH_MODEL`) до 200 самых частых (`seen_count`) названий, а тот
возвращает по JSON Schema из `importer/llm` сопоставление с утверждённым
ингредиентом или новую запись справочника — со статусом `draft`. Первый
большой проход после первичного импорта — командой
`cublyverse food ingredients resolve --limit N` (запускает владелец после
первичного импорта; та же логика, что у задачи, лимит обрезан до 200).
Команда и задача делят суточный бюджет: больше 200 названий в сутки модели
не уходит, счёт ведёт `food_resolve_runs`. Ответ проверяется целиком в памяти
до записи: строка не по схеме, ссылка на неизвестный ингредиент или неверный
код отдела отбрасывает весь ответ и ничего не пишет; годный ответ пишется
одной транзакцией. Проходов пересчёта по хранящимся рецептам нет:
синонимы подхватывает повторный `food import run` с теми же файлами.
Черновик не участвует в расчёте клетчатки и считается неопознанным для
проверки аллергенов (§4), пока владелец инсталляции не подтвердит его
командой `cublyverse food ingredients drafts` / `approve <id>` (отдельного
экрана нет).

**Основной ингредиент** (`is_main`) — ингредиент с наибольшими граммами среди
небазовых (`staple = false`); при равенстве или без граммов — первый
небазовый по порядку. По нему ставится `food_recipes.protein_kind`.

**Чистка шагов при импорте.** После исходного спаривания шагов с фото
шаги-«болтовня» без кулинарного действия отбрасываются ещё при импорте
(функция `alignSteps` в `importer/map.go`): сначала — прощальные и
похвальные шаги («Приятного аппетита», «Надеюсь, вам понравился…»,
«Готовьте с удовольствием» — по регулярным выражениям, отбрасываются
всегда), затем текстовые шаги без глагола действия из курируемого списка
русских основ (`жар`, `вар`, `туш`, `добав`, …), без цифры и без
временнóй/температурной метки словом («минут», «градус», …). Одно только
упоминание ингредиента шаг не сохраняет. Фото отброшенного шага уходит в
`ExtraImages` (хранится как дополнительное фото статьи, как фото шага-
прощания выше); фото рабочих шагов спариваются с сырыми шагами по индексу
до чистки (см. выше про `alignSteps`). Рецепт без оставшихся текстовых
шагов не импортируется (`ReasonNoSteps`). Переразметка шагов здесь не
делается: разметка ниже только переписывает сохранённые шаги.

**Разметка шагов.** Реализует требование показывать количества прямо в шаге
(FR-COOK-2). Только в фоне: при постановке рецепта в план (и при импорте по
ссылке, после выпуска). При открытии рецепта LLM не вызывается: если разметки ещё нет, шаги
показываются как есть, а кнопка «Ингредиенты» доступна (FR-COOK-3). Одна
разметка на рецепт одновременно (single-flight по `recipe_id`), дневной лимит
`FOOD_ENRICH_DAILY_LIMIT` (модель — `FOOD_ENRICH_MODEL`, запасная —
`FOOD_AGENT_MODEL`). LLM получает шаги и пронумерованные ингредиенты и
возвращает `refs`, `timers` и `text_annotated`. `text_annotated` — это
**переписывание** шага: чистая императивная инструкция; первое лицо,
ссылки на фото и похвалы убираются, все факты исходного шага (числа,
единицы, времена, температуры) сохраняются дословно, порядок действий —
тот же; предупреждения о безопасности сохраняют смысл. Выдумывать
ингредиенты, количества, времена, температуры, посуду и действия,
которых нет в шаге или списке ингредиентов, запрещено промптом, а
количество в квадратных скобках может стоять только там, где ингредиент
в шаге реально используется, и грамматически уместно.

Проверка ответа (`validateMarkup`, отказ — вся разметка отбрасывается,
причина только с позициями и счётчиками):

- ссылки на существующие позиции, сумма долей по ингредиенту ≤ 1;
- в `text_annotated` есть все числа, единицы, времена и температуры исходного
  текста;
- длина `text_annotated` без вставленных плашек `[...]` — от 0,7 до 1,5
  длины исходного шага (плашки — вставки по построению; без этого снятия
  короткий шаг с двумя плашками законно превышал 1,5×, и разметка всего
  рецепта отбрасывалась);
- новых чисел вне скобок нет: каждое число переписанного текста (кроме
  чисел внутри `[...]`) существует в исходном шаге (мультимножество);
- **починка `span`** (дёшево моделям с плохими span): для каждой ссылки
  сервер ищет неиспользованный скобочный сегмент, чьё количество
  совпадает с количеством строки ингредиента с учётом доли (допуск —
  больший из 1 и 5 %; диапазон строки принимает любое значение внутри
  диапазона; кг/л приводятся к г/мл), и ставит `span` сегмента; свой
  `span` модели побеждает только если уже совпал с подходящим сегментом.
  Нет подходящего сегмента — разметка отбрасывается. `span` таймеров
  проверяется только на границы, без починки;
- фото-шаги (пустой текст) в разметку не входят: размечаются только
  текстовые шаги.

При ошибке разбора или проверки (не при транспортной) — **один повтор**:
тот же запрос, предыдущий ответ модели (до 4000 рун) и последнее
пользовательское сообщение «Previous answer rejected: \<причина\>. Fix it
and return only the corrected JSON.» Вторая неудача отбрасывает разметку
как раньше (финальная причина пишется в лог); дневной лимит считается
по рецептам, повтор его не меняет. Не прошёл проверку дважды — разметка
отбрасывается. WebApp показывает `text_annotated` только как текст (без HTML).

**Дубли.** `dedupe_key`: отсортированные лексемы `to_tsvector('russian', …)`
нормализованного названия без слов «рецепт», «классический», «домашний»
(лексемы считает PostgreSQL запросом только для чтения, ничего не записывая)
плюс хеш MD5 отсортированных `ingredient_id` всех небазовых сопоставленных
строк. Рецепт, у которого не сопоставлено больше трети необязательных строк,
в группы не входит. Совпавшие каталожные рецепты связываются через
`canonical_id`; главная версия — среди `all_matched` (если такие есть в
группе) с наибольшим `rating_bayes`, при равенстве — с большим `views`,
затем с большим числом заполненных полей: так безопасная версия не прячется
за опасной. Рецепты пространств в группы не входят. Выбор считается в памяти
(по компактным записям прохода просмотра и хранящимся строкам) до записи и
пишется вместе с рецептами (для уже хранящихся строк — одним обновлением в
конце прогона). Оценки и избранное ссылаются на конкретный рецепт, а группа
собирается при чтении, поэтому выбор дублей ничего сохранённого не меняет.

**Общий рейтинг.** Байесовское среднее
`rating_bayes = (C·m + n·r) / (C + n)`: `r` — оценка рецепта, `n` — число
голосов, `m` — средняя оценка источника (считается проходом просмотра по
множеству импорта), `C = 50`.

- eda (датасет, после выпуска): `r` и `n` — из датасета, если там есть оценка и число голосов
  (имена колонок — в F2-11); нет — `n = 0`, рейтинг равен `m`. После выпуска,
  для eda.ru и food.ru с сайта: `r` и `n` из `aggregateRating`.
- povarenok: `lp` — лайков на 1 000 просмотров, `r = 3,5 + 1,3 · min(1, lp / 30)`
  (линейно от 3,5 при 0 до 4,8 при 30 и выше), `n = ⌊likes / 10⌋`; без
  просмотров или лайков `n = 0`, рейтинг равен `m`.
- При равном `rating_bayes` выше рецепт с большим числом просмотров `views`
  (решение владельца 13.12.2026: больше просмотров — больше интереса). У
  povarenok лайки есть только у ~23 тыс. из ~120 тыс. рецептов, остальные
  получают одинаковое `m`, и порядок между ними задают просмотры.
- Формулы и константы — в `importer/rating.go`, их проверяет N-4.

**Клетчатка и ярлыки.** Клетчатка на порцию = Σ(граммы × клетчатка на 100 г) /
порции по ингредиентам со статусом `approved`. Если у части ингредиентов нет
граммов, они не учитываются и ставится `fiber_partial`. Ярлыки на порцию
одинаковые для всех источников: `fiber_high` — клетчатка ≥ 5 г, `low_fat` — жиры ≤ 10 г (FR-SET-5).
Для povarenok порция = КБЖУ «готового блюда» / порции, если порции указаны,
иначе расчёт по ингредиентам; если ни то ни другое — ярлыка нет.

**Тип блюда, кухня и посуда** — по рубрикам источника и словарю слов в
названии и шагах («суп», «рагу», «каша»; «духовка», «мультиварка», «казан»).
Кухня сводится к коду `food_cuisines`; неизвестная — `other`. Закуски и
бутерброды получают `snack` (в povarenok — рубрика «Закуски»), остальное
неопознанное — `other`.

## 4. Подбор недели

Чистые функции в `suggest/`. Без LLM, детерминированно для одного `seed`.
`seed` (по умолчанию — ISO-год недели × 100 + номер недели ISO) добавляет к
очкам каждого кандидата сдвиг от −0,3 до +0,3 из хэша `(seed, recipe_id)`:
другой `seed` даёт другую, но столь же разумную неделю («Собрать заново»).
При равенстве очков выигрывает меньший `id`. «Сегодня» и все даты — в `food_prefs.timezone`.

**Приём пищи → тип блюда:**

| Приём | `dish_type` |
|---|---|
| `breakfast` | `breakfast`, `porridge`, `snack` (только бутерброды, см. ниже) |
| `lunch` | `soup`, `stew`, `main` |
| `dinner` | `main`, `stew` |
| `snack` | `snack`, `salad`, `bake`, `dessert`, `drink` |

Выпечки (`bake`) на завтрак нет: хлеб — не завтрак и готовится долго. Салата
на обеде и ужине нет: слот обеда/ужина занимает сытное блюдо (суп, горячее
или рагу), а не закуска; салат остаётся перекусом. Отдельного типа
«бутерброды» в таксономии нет — `snack` смешивает все закуски с
бутербродами, поэтому на завтрак из `snack` допускаются только рецепты,
которые опознаны как бутерброды (`suggest.IsSandwich`): слово бутерброда в
названии (бутерброд, сэндвич, брускетта, канапе) или рубрика «Бутерброды»
источника (`source_rubrics`). У завтрака свой лимит времени
`breakfast_max_min` (по умолчанию 20 минут, в настройках «Покушать»):
он не расширяется на этапе +50 %, а рецепт с неизвестным временем на
завтрак не предлагается, кроме избранных (`Favorite`) и любимых известных
блюд (`Known > 0`) — их выбор объясняется в причинах слота («избранное
блюдо без известного времени»); для остальных приёмов неизвестное время
проходит любой лимит, как раньше. Соответствие приёма и типов блюд —
единственный источник правды `suggest.MealDishTypes` (алиас отдаёт
`food.MealDishTypes`): его читают подборщик, агент-планировщик, поиск по
приёму и SQL-пул.

`snack` и `side` — не самостоятельный обед или ужин: подбор сам их в `lunch` и
`dinner` не ставит (вручную поставить можно). Приёму `snack` подходит `snack`,
а `food_plan_suggest` может вернуть агенту `side` и `snack` как гарнир к
основному блюду. Автоматической пары «основное + гарнир» нет: запись плана
одна на слот (§2).

1. **Кандидаты** — SQL-предфильтр: главные версии каталога и рецепты
   пространства, не скрытые, подходят приёму пищи, вся посуда есть в
   пространстве. Исключены:
   - рецепты, небезопасные для любого участника с аллергией («Аллергены»
     ниже; в SQL — по сохранённым `allergens` и `all_matched`);
   - `never_ingredients` участников и `never_suggest` (по группе дублей);
   - блюда со статусом `planned` или `cooked` в пределах 14 дней до и после
     дня слота (по группе дублей), кроме избранных.

   Исключения действуют на всё объединение: из оставшихся для каждого
   приёма пищи берутся 2 000 лучших по `(rating_bayes, views)`, все из
   `food_known_dishes(liked)` и рецепты пространства. Для завтрака срез
   делается после фильтра в SQL: в пул попадают только рецепты в пределах
   `breakfast_max_min` (избранные — исключение) и бутерброды из `snack`
   (рубрика «Бутерброды» или слово бутерброда в названии, зеркально
   `suggest.IsSandwich`), поэтому быстрые завтраки не вытесняются за срез
   длинными или не-бутербродными строками с высоким рейтингом.
2. **Оценка** в памяти. Веса — константы в `suggest/weights.go`, не
   настраиваются:

   | Признак | Очки |
   |---|---|
   | `rating_bayes` | ×1 (0–5) |
   | оценка семьи (среднее звёзд участников) | +(среднее − 3) |
   | в `food_known_dishes(liked)` / `avoid` | +2 / −3 |
   | кухня в `cuisines_prefer` / `cuisines_avoid` | +1 / −3 |
   | ярлык `fiber_high`, `low_fat` | +0,5 каждый |
   | клетчатка при заданной цели (`fiber_goal_g`, см. ниже) | `FiberGoalWeight (2.0) × clamp(клетчатка/цель, 0, 1)`; неизвестная клетчатка — 0 без штрафа |
   | белок при пресете `protein` (см. ниже) | `ProteinGoalWeight (2.0) × clamp(белок/40, 0, 1)`; неизвестный белок — 0 без штрафа |
   | калории при пресете `light` (см. ниже) | `−2.0 × clamp((ккал−350)/450, 0, 1)`; неизвестные калории — 0 без штрафа |
   | доля ингредиентов, которые есть дома (`have`; базовые — есть, пока нет `out`) | +2 × доля |
   | продукт дома со сроком от 0 до 3 дней от сегодня (просроченные — 0) | +2 |
   | `dislike_ingredients` участника | −2 за каждый |
   | совпадение с тегами причин отказа (`notes.tags`) | −1 за каждый |
   | тот же вид блюда уже на неделе (семейство, см. шаг 3) | −1 за каждое такое блюдо |
   | мучное блюдо при уже поставленных мучных на обед+ужин (шаг 3) | −1,5 за каждое |
   | `soup` на обед, пока в неделе меньше двух обеденных супов | +1,5 |
   | время сверх лимита дня | исключено |

   Избранные (`Favorite`) от штрафов и потолков шага 3 освобождены — как и
   от окна повтора, — но сами в счётчики недели попадают. Бонус супа (+1,5)
   ниже `known liked` (+2): любимое известное блюдо проигрывать супу только
   из-за бонуса не должно при равных рейтингах.

   **Цель по клетчатке.** Преференс пространства `food_prefs.fiber_goal_g`
   (г/день, `NULL` — цели нет) задаёт цель по умолчанию; генерация может
   переопределить её на один запуск балансом `balance: "fiber"` («Неделя с
   упором на клетчатку» в меню недели): действующая цель запуска — преф,
   когда задан, иначе `FiberRunGoalG = 30` г/день (константа в пакете
   food). Без переопределения действует только преф. Пока цель > 0,
   мучной штраф применяется и на завтраках, а счётчик недели учитывает
   мучные завтраки наравне с обедом и ужином (раньше — только обед+ужин);
   потолки мучного при этом не меняются и по-прежнему касаются только
   обеда+ужина. Неизвестная клетчатка кандидата бонуса не получает и не
   штрафуется. Причина выбора называет клетчатку («клетчатка 6 г»).

   **Пресеты баланса запуска.** `balance` генерации — один из пресетов
   (`fiber`, `protein`, `light`; без поля — обычный запуск), сервис
   прокидывает его в `suggest.Input.Balance`, а агент-планировщик получает
   его же в payload (`"balance"`) и строкой системного промпта. `fiber` —
   цель по клетчатке выше. `protein` («Неделя с упором на белок»): бонус
   `ProteinGoalWeight (2.0) × clamp(белок_порции/40 г, 0, 1)`, причина
   «белок N г»; 40 г — порог насыщения щедрого мясного/рыбного основного
   блюда (150–200 г готового мяса), полное начисление выше не даёт белку
   перебивать рейтинг и вкусы. `light` («Лёгкая неделя»): штраф
   `−2.0 × clamp((ккал_порции−350)/450, 0, 1)` при калориях выше 350,
   полное начисление с 800 ккал (богатое основное блюдо), причина
   «калорийно» в разбивке;
   рампа 350–800 вместо ступеньки. Неизвестные белок/калории ни бонуса,
   ни штрафа не получают. Константы — в `suggest/weights.go`. Неизвестный
   пресет — `400`.

3. **Неделя** — жадный проход по дням, начиная с сегодняшнего (прошедшие
   дни недели не заполняются), внутри дня — в порядке приёмов. Один
   `protein_kind` (кроме `none`) не два раза подряд.
   **Компоненты, а не блюда:** рецепты, чьё название — само тесто
   (`suggest.IsDoughComponent`: после нормализации «тесто» — первое или
   второе слово названия, напр. «Постное тесто для вареников…», «Просто
   тесто»), подбор и замены никогда не предлагают; блюда, где тесто —
   ингредиент («Креветки под слоёным тестом»), не затронуты. Ручная
   постановка в план не меняется.
   **Баланс недели** ведётся состоянием прохода (назначенные и устоявшиеся
   `cook`-блюда; `leftover` того же блюда не пересчитываются):
   - *Семейство* блюда (`suggest.FamilyKeys`) — лист рубрики источника
     после стемминга («Оладьи», «Пельмени, манты, хинкали») и основа
     заглавного слова названия (`Кабачковые оладьи` и `Оладьи на пиве`
     сталкиваются по «оладь»; родовые слова «суп», «салат», «каша», «блюдо»
     идентичности блюда не несут и ключа не дают). Завтраки и пара обед+ужин считаются
     раздельно, внутри пары — вместе: вареники на обед блокируют вареники
     на ужин в основной стадии.
   - *Мучное* (`suggest.IsFloury`): рубрика «Мучные блюда» в цепочке или
     мучное слово в листе рубрики — первично; заголовочное слово
     пельмен/вареник/мант/хинкал/паста/лапша — узкий запасной вариант
     («Суп с лапшой» — суп, а не мучное).
   - Потолки по стадиям шага 4: основная — семейство ≤ 1, мучного на
     обед+ужин ≤ 2; запасная — семейство ≤ 2, мучного ≤ 3; затем время
     +50 % без потолка мучного; последняя — без обоих потолков, чтобы слот
     заполнялся и из односемейного пула (например, одни оладьи на завтрак).
   **Супы на обед:** пока различных обеденных супов меньше двух, суп-кандидат
   на обед получает +1,5 (причина «суп на обед»); после прохода — гарантия
   в духе «рыбы и бобовых»: наименьший по очкам обычный (не `cook`,
   не избранный, не `known liked`, не рыба/бобовые) обеденный слот
   заменяется лучшим супом, пока супов не станет два или не кончатся
   кандидаты/заменяемые слоты.
   Варка впрок: блюдо
   `soup` или `stew` на обед становится `cook`, а следующие обеды этой же
   недели (до двух), которые есть в `meals` и заполняются этим проходом, —
   `leftover` с тем же `recipe_id`, `title_snapshot` и порциями слота;
   порции записи `cook` = `servings` × (1 + число `leftover`).
   **Ужин на обед:** при `dinner_to_lunch` каждый новый ужин (`cook`) без
   варки впрок оставляет одну порцию `leftover` в обеде следующего дня той же
   недели, если этот обед есть в `meals`, заполняется проходом и не занят
   другой варкой впрок (в воскресенье остатков нет). Остаток ссылается на
   ужин (`leftover_of`) и лежит в слоте `lunch`, а порции ужина — `servings` × 2.
   При ручной постановке ужина без `leftover_days` сервер ставит такой же остаток
   в пустой обед следующего дня; явный `leftover_days` (в том числе 0)
   отключает его, и остатки идут в тот же приём пищи, как раньше. WebApp поэтому
   не присылает `leftover_days`, пока человек не выбрал «+1/+2/+3».
   Без настройки то же делает кнопка «И на обед следующего дня»
   (`POST /plan/{day}/dinner/next-lunch`), и она может перейти в новую неделю.
   **Рыба и бобовые:** после прохода, если в неделе нет `fish` (затем
   `legume`), запись `cook` с наименьшими очками среди обедов и ужинов
   (не `leftover`, без варки впрок) заменяется лучшим кандидатом этого слота
   с нужным `protein_kind`; нет кандидата — правило пропускается.
4. **Пустой пул** для слота: окно повтора сокращается до 7 дней, затем лимит
   времени +50 %; потолки семейства и мучного ослабляются по стадиям шага 3
   и снимаются на последней; если пусто и так — слот остаётся пустым с
   причиной.
5. **Причины**: каждому выбору — 1–2 строки из признаков с наибольшим вкладом.
6. **Замены** (`alternatives`): три лучших кандидата слота с разными
   `protein_kind`, если возможно. Компоненты-тесто исключены; недельные
   потолки семейства и мучного к заменам не применяются.

**Готовые запасные варианты слота** (`food_plan_entries.alternatives`,
00047). У каждого заполненного слота завтрака/обеда/ужина хранятся до двух
запасных рецептов (`PlanSwapOptionsCount = 2`), чтобы заменить блюдо можно
было в один тап с экрана недели. При генерации варианты считаются сразу:
ИИ-планировщик предлагает их вместе с назначениями (те же проверки: пачка,
тип блюда, лимит времени, не тесто, группа не занята в неделе; пожелания
семьи учитываются), а детерминированный подбор добирает недостающие из
ранжированных кандидатов — блюдо не из уже стоящей недели, сначала разные
`protein_kind`. Без ИИ — чисто детерминированно. Ответ `GET /plan` отдаёт
варианты с `id`, названием, минутами и фото (разрешаются одним запросом на
неделю). Записи, запланированные до колонки, получают варианты лениво при
первом чтении недели (один пул на все пустые слоты, результат сохраняется).
`POST /plan/{day}/{slot}/swap` меняет блюдо на вариант с сохранением
порций одного дня и варки впрок (остатки пересоздаются на тех же днях,
если все ещё `planned`; история `cooked`/`skipped` не трогается — тогда
старые остатки становятся обычными, а новые встанут в следующие пустые
слоты); заменённое блюдо становится первым вариантом — обратный свап тем
же тапом. Ручная замена (`PUT`, применение предложения) делает то же с
заменяемым блюдом. У `leftover`, `cooked`, `skipped` и `snack` вариантов
нет; небезопасный вариант — `409 unsafe_recipe` без `allow_allergen`, как
обычная ручная постановка.

`POST /plan/generate` записывает план: `mode = empty` заполняет только пустые
слоты, `mode = all` заменяет записи `planned`; `cooked` и `skipped` не
трогаются, комментарии остаются. Расписание недели — `food_prefs.meals.days`
(понедельник..воскресенье); подборщик и ИИ-планировщик заполняют только
слоты этих списков, `snack` в него не входит никогда. Перед записью, в
обеих режимах, генерация удаляет записи `planned` в слотах
`breakfast`/`lunch`/`dinner`, которых больше нет в расписании дня
(день выключили после планирования — иначе такая запись жила бы вечно);
если удалённая запись — сваренное впрок блюдо (`cook`), удаляются и его
ещё запланированные остатки (`leftover`) где угодно в неделе, а
приготовленные остатки остаются. Записи `cooked`/`skipped` генерация не
удаляет никогда; ручные перекусы (`snack`) не создаются и не удаляются —
они переживают любую регенерацию. Записи, оставшиеся вне расписания после
ручной постановки, показываются отдельно («вне расписания»). Лимиты
времени (`weekday_max_min`/`weekend_max_min`/`breakfast_max_min`) при этом
остаются будни/выходными: суббота и воскресенье считаются выходными
независимо от своего списка приёмов.

**ИИ-планировщик (Hermes, опционально).** Когда в пространстве включён
`food_prefs.agent_planner` и агент настроен на сервере (`FOOD_AGENT_*`),
генерация сначала спрашивает Hermes — не вместо детерминированного
подборщика, а поверх него (`agentplan.go`):

- Кандидаты — тот же scored pool (SQL-предфильтр уже применил посуда/
  аллергены/«не ем»/окно повторов; оценка — те же веса), ранжированный
  детерминированным скорингом (`suggest.RankCandidates`). Пачка 1 — до
  ~180 кандидатов по пулам нужных приёмов (завтрак ~40, обед+ужин общий
  пул ~140, перекус ~30; дедуп по рецепту). Компактная нагрузка: `id`,
  название, тип, белок, кухня, минуты (`null` — неизвестно), рейтинг,
  семья (лист рубрики), `floury`. Слоты — только заполняемые в этой
  генерации (режим `empty`/`all`, прошедшие дни и `cooked`/`skipped`
  исключены), с их лимитами времени.
- Пожелания семьи (`planner_instructions`, до 2000 символов, «Инструкции
  для ИИ» в настройках) передаются полем `household_instructions`; они
  перевешивают предпочтения разнообразия, но не лимиты слотов и типы блюд.
  Вместе с ними у кандидатов передаются `fiber_g`, `protein_g`, `kcal`.
  Без ИИ-планировщика пожелания не читаются.
- Ответ (JSON mode, температура 0.2): `{"assignments":[{day, slot,
  recipe_id}], "need_more": false}` или `{"need_more": true, "reason"}`.
  Парсинг защитный (код-фейсы и проза вокруг JSON срезаются). Раундов —
  максимум 3: если агент попросил ещё (`need_more`) или остались
  незаполненные слоты и есть ещё кандидаты, следующая пачка — следующие
  по скорингу кандидаты и только незаполненные слоты, со сводкой уже
  принятых ограничений (семьи, мучное, супы). Базовая подсказка Hermes
  огромна (~16 тыс. токенов на каждый вызов на его стороне), поэтому
  раундов не больше трёх. После каждого вызова (планировщик и разметка
  шагов) клиент удаляет сессию Hermes по заголовку `X-Hermes-Session-Id`
  (`DELETE /api/sessions/{id}`): вызовы одноразовые и без контекста между
  собой, треды не накапливаются в профиле. Голосовые запросы сессию не
  удаляют.
- Go проверяет каждое назначение до принятия: слот существует и
  заполняемый; рецепт — из отправленных пачек; тип подходит приёму
  (пулы выше; завтрак — только `breakfast`/`porridge`/бутербродный
  `snack` и только с известным временем в пределах лимита завтрака);
  время в пределах лимита слота; не тесто-компонент; группа не занята
  стоящими блюдами недели или уже принятыми; семейство — жёсткий потолок
  ≤ 2 (мягкий ≤ 1 доводит детерминированный подбор); мучное на
  обед+ужин — жёсткий потолок ≤ 3 за неделю. Недействительное назначение
  просто выпадает в детерминированное заполнение (счётчики причин — в
  журнал, без текста). Избранное освобождено от потолков, как в
  детерминированном подборе, но в счётчики недели попадает.
- Принятые назначения становятся pinned-записями (`suggest.Kept` с
  `Pinned`): `suggest.Plan` выдаёт их как есть и сеет ими состояние
  баланса недели (семейства, мучное, обеденные супы — по точному рецепту),
  а остальные слоты заполняет и чинит как раньше, включая гарантии
  «два обеденных супа» и «рыба/бобовые» поверх принятого. Pinned-блюда
  не становятся варкой-впрок и фиксапы их не заменяют.
- Агент не настроен, выключен префом, ошибается, таймаутит (таймаут
  планировщика `FOOD_AGENT_PLANNER_TIMEOUT`, по умолчанию 120 с — обычный
  таймаут агента 25 с слишком мал для больших пачек) или отвечает мусором
  — раунды останавливаются, и неделя собирается ровно как раньше,
  детерминированно. `agent_used`/`agent_rounds` результата говорят,
  участвовал ли агент и сколько вызовов сделано.

Hermes в голосовом процессе по-прежнему получает кандидатов из
`food_plan_suggest` и составляет предложение под просьбу человека.

### Аллергены

Проверка одна для всех путей, где рецепт попадает в план: подбор, замены,
`PUT /plan/{day}/{slot}`, применение предложения. Рецепт небезопасен для
участника с аллергией, если хотя бы одно:

- у ингредиента в `allergens` есть аллерген участника;
- в нормализованном `raw` любой строки есть основа слова или составной
  продукт из `nutrition/allergens.go` для его аллергена;
- любой ингредиент рецепта не сопоставлен или сопоставлен с черновиком.

Чтобы фильтр работал в SQL по всему каталогу, у рецепта хранятся
`allergens[]` (объединение аллергенов ингредиентов и найденных по тексту) и
`all_matched` (все ингредиенты сопоставлены с подтверждёнными; строки
«по вкусу» без продукта, например «соль, перец по вкусу», сопоставляются с
базовыми продуктами справочника). Пересчёт — при импорте (все значения
считаются в памяти до записи) и правке рецепта пространства, при
подтверждении черновика и при изменении `nutrition/allergens.go` — повторным
прогоном `food import run` с теми же файлами. Для участника с аллергией
подбор берёт только `all_matched` и без пересечения `allergens`.

Реализация (F2-8): нормализация аллергенов идёт после сопоставления
ингредиентов, в том же прогоне в памяти.
Строка без ингредиента, с черновиком или рецепт вовсе без строк дают
`all_matched = false`; текстовый барьер читает `raw` всех строк, и аллергены
неопознанной строки тоже попадают в `allergens`. Слова-исключения («кокосовое
молоко», «мускатный орех», «томатная паста», «кабачковая икра») вычёркиваются
до проверки. `cublyverse food ingredients approve <id>` сразу пересчитывает
этапы `ingredients` и `allergens`.

**Стало небезопасным позже** (аллергия добавлена, пришёл участник): `GET /plan`
считает `unsafe_for` для каждой записи по тем же правилам; запись остаётся,
клиент показывает «небезопасно для X», «Приготовили» и `move` просят
подтверждения. В «Купить» такая запись продолжает давать продукты.

**Признаки причин** (`notes.tags`): `fatty` — жиры > 20 г на порцию; `long` —
`total_min` > 60; `spicy` — ингредиент со `spicy = true` в справочнике (чили,
хрен, аджика и т. п., сиды F1-3); `ing:<id>` — рецепт содержит продукт.
«Не ем» (`never_ingredients`) проверяется по `ingredient_id`, по заголовку
и по основе названия продукта в нормализованном `raw` matched-строк;
неопознанные строки нарушением не считаются. Обе стороны приводятся к одной
русской нормализации: Fold (нижний регистр, «ё» как «е»), стемминг snowball
`russian` (`internal/searchtext.StemWord`, то же, что `to_tsvector('russian',
…)` в PostgreSQL), «й» как «и». Слова совпадают, когда равны их основы, равны
их скелеты без беглых «е»/«о» («перец»/«перц» → «прц», длина ≥ 2) или одна
основа — префикс другой длиной ≥ 3 («кур»/«куриц»); у многословных названий
(«перец черный», «яйцо куриное») сравниваются существительные, прилагательные
(«черный», «куриное») отбрасываются. «Лукум» (рахат-лукум) — нейтрализатор,
как в аллергенах: за «лук» не считается. Правило одно для подбора, поиска,
ручной постановки (`409 unsafe_recipe`), чтения агента и карточки
(«небезопасно для X»); ложные срабатывания предпочитаются пропускам.

Подбор и поиск небезопасные рецепты не показывают. `GET /recipes/{rid}` отдаёт
рецепт с предупреждением. Поставить его в план можно только человеку в
WebApp, явно нажав «всё равно поставить» (`allow_allergen: true`); через
предложение агента — нельзя.

## 5. Список «Купить»

«Купить» — один явный список на пространство, которым управляет человек; он
не делится по неделям. Строками становятся только сохранённые строки
`food_shopping_manual` (добавленные руками, голосом, агентом или кнопкой
«Добавить всё для рецептов»; строки прежних недель слиты миграцией 00051).
План и «Дома» никогда не добавляют и не удаляют строки сами: они лишь
размечают их при чтении. Расчёт — чистая функция `shopping.Build(entries,
pantry, products, manual, overrides, purchases, aisle_order) → []Line`.

1. Строки одного `product_key` складываются в граммах, если известны
   `grams`, `piece_grams` или `ml_grams`; иначе — только в одинаковых
   единицах, разные единицы перечисляются в той же строке (`more`). Неточные
   части («по вкусу», «пучок», без числа) не суммируются и при наличии числа
   не показываются.
   Одна введённая единица массы или объёма остаётся как есть; разные
   складываются в мере продукта (`default_unit` справочника):
   - `pcs` — в штуках, пересчитанное из веса округляется вверх до целых («яйца
     10» + 110 г → 12 шт). Если покупная «шт» отличается от рецептурной
     (`shop`, банка), штуки из списка покрывают рецепты, а не прибавляются к
     ним: головка чеснока и 3 зубчика — 1 шт;
   - `l`, `ml` с известной `ml_grams` — в мл, от 1000 в л («молоко 1 л» +
     «молоко 500» → 1,5 л);
   - остальное (весовое, нет плотности) — в граммах или рядом в своих
     единицах.
   Каждая строка несёт `default_unit` продукта.
2. Применяются `food_shopping_overrides` пространства: `qty` заменяет итог
   строки, `hidden` скрывает её. Явное добавление продукта (руками, голосом,
   предложением или кнопкой рецептов) очищает правку, так что команда
   человека всегда первоочередна: добавленное видно, даже если продукт есть
   дома, скрыт или нужен рецепту.
3. Удаление строки (в том числе последней явной части продукта) убирает её из
   списка; план её не возвращает. Кнопка «Добавить всё для рецептов» —
   отдельное явное действие.
4. Строка с записью в `food_purchases` показывается купленной с количеством
   из покупки, в режиме «В магазине» — скрыта.
5. **Подсказка о плане.** Если продукт нужен записям плана недели со статусом
   `planned` и `cook_mode = cook` (ингредиенты × порции записи / порции
   рецепта), строка несёт `sources` — блюда с днём записи (`title`, `day`),
   для которых он нужен; один рецепт в разные дни даёт отдельные подсказки.
   `cooked`, `skipped` и остатки в подсказку не входят. Подсказка не добавляет
   строку.
6. **Подсказка о «Дома».** Строка несёт `have` (`have`, `low` или `none`) —
   насколько её закрывает «Дома», без вычитания и без смены количества:
   непросроченные опознанные строки; `have` без количества или сумма `have` в
   граммах/той же единице не меньше количества строки — `have`; меньше или
   только `low` — `low`; иначе `none`. Базовый продукт (`staple`) без строки
   в «Дома» здесь не считается имеющимся (`none`): пометка «есть дома» пишется
   только по реальной строке. Остаток меньше 0,001 не считается.
7. **«Добавить всё для рецептов»** (`POST /shopping/recipes {week?}`) считает
   продукты записей `planned`/`cook` выбранной недели плана (по умолчанию
   текущей) функцией `shopping.PlanNeeds` и создаёт из них явные строки с
   `origin = recipe` в едином списке. Продукты, у которых в списке уже
   есть строка, не трогаются (`skipped`), поэтому повтор безопасен; удалённый
   продукт вернётся, только если нажать кнопку снова. Свободные строки без
   `ingredient_id`, у которых не заполнены `qty`/`grams`, разбираются по
   `raw` как при импорте (название + количество), чтобы «Лук — 1 шт» стал
   «Лук · 1 шт», а не строкой «по вкусу». Яичные желтки и белки
   перед материализацией сводятся к яйцам (`shopping.MergeEggNeeds`): одно
   яйцо закрывает и желток, и белок, поэтому к целым яйцам добавляется
   большее из числа желтков и белков, округлённое вверх; граммы переводятся
   по весу штуки. Несводимые единицы остаются отдельными строками.

**Очистка списка.** `POST /shopping/clear {week?}` удаляет все явные строки
единого списка пространства, правки строк и отметки покупок. План и рецепты
строк не создают, так что после очистки список пуст, пока человек снова
что-нибудь не добавит; строки «Дома», созданные покупками, остаются в
кладовой. Ответ — `{cleared}`; устаревший `week` принимается и игнорируется.

**Есть ли дома** (FR-REC-3; та же функция для фильтра «есть дома», `have_min`
и очков подбора). Для ингредиента рецепта с нужным количеством под порции:
базовый (`staple`) — «есть», пока в «Дома» нет его строки `out`; не опознан
или нет строк «Дома» с этим `ingredient_id` — «нет»; есть непросроченная строка `have` без
количества или сумма непросроченных `have` (в граммах или той же единице) не меньше нужного —
«есть»; меньше нужного, количество не переводится или есть только `low` —
«мало»; только `out` — «нет». Доля «есть дома» = число «есть» / число строк
ингредиентов рецепта.

**«Добавить недостающее»** создаёт явные строки для «мало» и «нет» с
недостающим количеством. Если рецепт уже стоит записью `cook` в плане этой
недели, клиент показывает «уже в покупках» вместо кнопки (продукты рецепта
появляются в списке только через «Добавить всё для рецептов» или это
добавление).

**Покупка.** `PUT /shopping/{product_key}/bought {bought: true, op_id}` (устаревший `week` игнорируется)
создаёт `food_purchases` с количеством строки и строку «Дома»: `name` —
название строки списка, `level = have`, количество из покупки, `location` по
отделу продукта (`frozen` → `freezer`; `produce`, `dairy`, `meat_fish` →
`fridge`; остальное → `pantry`), `expires_on` = сегодня + `default_shelf_days`,
если он есть, `purchase_id`. `bought: false` удаляет покупку; строку «Дома» —
только если её не меняли после покупки, иначе лишь снимает `purchase_id`.
Повтор с тем же `op_id` ничего не делает.

### Виджет в Telegram

`POST /shopping/widget {week?, audience}` отправляет единый список
интерактивным HTML-виджетом Telegram (Bot API 10.4, статический виджет без
`is_shared`, `allow_queries = true`; `week` устарел и игнорируется): `audience = self` — только в личный чат
вызывающего, `family` — каждому участнику пространства с привязкой Telegram
(включая вызывающего), каждому в его личный чат. Виджеты работают только в
личных чатах с ботом и не пересылаются; участник без привязки попадает в
`unreached`. Пустой список (нет не скрытых строк) ничего не отправляет
(`empty: true`). Если Telegram отклонил HTML-виджеты для бота
(`INPUT_MEDIA_WIDGET_NOT_ALLOWED`), ответ получает `unavailable: true`, а
получатели — `unreached`; текстовая отправка `POST /shopping/share` остаётся
запасным вариантом.

- **Код и состояние.** HTML неизменен после отправки; состояние живёт в
  `chat_data` сообщения (≤ 1024 байт UTF-8) и пересобирается из списка при
  каждом изменении. Компактный JSON: `n` — всего строк, `m` — сколько не
  поместилось, `r` — строки `[короткий id, название, количество, куплено
  0/1]` в порядке списка; статус в HTML показан явно (`🟧`/`✅`). Названия и количества режутся,
  строки добавляются, пока JSON помещается в лимит; при переполнении
  остаётся валидный JSON с префиксом строк и счётчиком `m`. Сам HTML
  проверяется на 32768 байт и 4096 байт после zlib уровня 9
  (`unibot.ValidateWidget`).
- **Короткий id.** `sha256(product_key)[:10]` шестнадцатеричными символами:
  запрос `t:<id>` переживает пересортировку, правку количества и отметку.
  Сервер ищет id только в текущем списке и никогда не доверяет данным
  виджета.
- **Запрос.** Нажатие строки вызывает `TelegramWidget.request("t:<id>")`;
  бот получает `widget_query` (нужен `widget_query` в `allowed_updates`),
  проверяет отслеживаемое сообщение по `(platform, conversation_id,
  remote_message_id)`, что оно принадлежит именно этому пользователю и он
  ещё участник пространства, находит строку по короткому id в едином списке и вызывает
  `SetShoppingBought` с новым `op_id` (`!line.Bought`). Ответ
  `answerWidgetQuery` — маленький JSON `{"ok":true}` или
  `{"ok":false,"e":"короткий текст"}`; ровно один ответ на запрос обязателен
  (15 секунд), runtime отвечает пустым, если обработчик не успел.
- **Синхронизация.** `SetShoppingBought` и любая правка списка из WebApp
  зовут `notify(NotifyShopping)`; хук запускает фоновый
  `SyncShoppingWidgets(workspace_id)` с ограниченным таймаутом. Он читает
  отслеживаемые сообщения, для каждого получателя пересобирает состояние из
  `ShoppingList` (проверяя членство; ушедшего участника строка удаляется) и
  вызывает `editMessageWidgetData`. Ошибка одного сообщения (удалено,
  заблокировано) не мешает остальным; «message is not modified» считается
  успехом. Одна правка виджета расходует лимит отправки сообщений бота.

### Живое сообщение списка

`POST /shopping/live {week?, audience}` отправляет единый список обычным
сообщением со ссылкой на вкладку «Купить» в WebApp:
`<корень приложения>/food?tab=shopping` (корень тот же `webAppURL`, что у
кнопки предложений; `week` устарел и игнорируется). `self` — только вызывающему,
`family` — всем участникам пространства, включая вызывающего. Сообщение идёт
через очередь `internal/outbox`: каждый получает его своим способом
доставки и привязками (`auth.User.DeliveryMode`: Telegram, Matrix или оба с
fanout и запасным вариантом), а каждая дошедшая копия пишется в
`food_shopping_live_messages` по платформе.

- **Текст.** Отделы в порядке пространства; у каждой позиции явный статус:
  `🟧` — не куплено ещё, `✅` — куплено; скрытые не выводятся. Длина
  ограничена заметно ниже лимита Telegram (4096 байт; эмодзи считаются UTF-8
  байтами в обоих вариантах — plain и HTML); при обрезке добавляется «…и ещё
  N позиций — откройте список в приложении.».
- **Ссылка.** В Telegram — inline-кнопка `open_app` на ссылку (в личном чате
  WebApp-кнопка работает), в Matrix — ссылка в `body` и `formatted_body`.
  Правка в Matrix тоже рендерит ссылочные действия, поэтому ссылка не
  пропадает после обновления.
- **Синхронизация.** Любое изменение списка по-прежнему зовёт
  `notify(NotifyShopping)`; тот же хук запускает фоновый
  `SyncShoppingLiveMessages(workspace_id)`. Он правит отслеженные сообщения
  на месте в течение 24 часов после отправки, просроченные строки удаляет,
  строки ушедших участников удаляет хук членства, а удалённое или
  заблокированное сообщение не мешает остальным и не влияет на мутацию.
  Ответ «message is not modified» считается успехом.
- **Сбой мессенджера.** Сообщение ждёт в очереди, перед отправкой список
  берётся заново; новая отправка заменяет ту, что ещё ждёт. Ответ API не ждёт
  мессенджер: `reached` — участники с привязкой.

## 6. Совместная работа

### Права

- Каждый метод сервиса начинается с `workspace.Service.RequireApp(..., AppFood)`.
  Чужое пространство выглядит несуществующим.
- Каталог только для чтения: запросы выбирают
  `workspace_id = $ws OR workspace_id IS NULL`; `PATCH` каталожного рецепта —
  `403 catalog_read_only` (копия в пространство — FR-CAT-12, позже).
- Настройки пространства (`food_prefs`) меняет любой участник.
- Свои предпочтения меняет только сам участник. `GET /prefs` отдаёт всем
  участникам аллергии, «не ем» и «не люблю» каждого (без `notes` и `notify`):
  они нужны подборщику и объясняют исключения. `notes` видит только владелец.
- Участник вышел из пространства — его предпочтения перестают учитываться
  (запросы предпочтений соединяются с `workspace_members`), его потоки
  закрываются.

### Обновления у второго участника

Поток событий (SSE) `GET /api/v1/workspaces/{id}/food/stream?week=<понедельник>`.
Защита от рассинхрона — первым сообщением всегда идёт снимок: любое
подключение и переподключение начинается с полного состояния, догонять
пропущенное не нужно. Поток по-прежнему привязан к неделе плана, но
`shopping` в снимке и событиях — единый список «Купить» пространства.

**События:**

| Событие | Данные | Когда |
|---|---|---|
| `snapshot` | план недели, «Дома», единый список «Купить» пространства (явный список с подсказками недели плана), ручные строки, настройки и предпочтения (как `GET /prefs`), предложения `pending`, присутствие, `server_time`; каждая секция — в той же форме, что одноимённый REST-ответ, чтобы клиент клал её в кэш как есть | первым сообщением |
| `change` | `{entity, key, week?, op: upsert\|delete, row?}` | после коммита изменения |
| `shopping` | Единый список «Купить» пространства целиком | после изменений, влияющих на список, не чаще раза в 300 мс |
| `presence` | список участников в модуле | при подключении и отключении участника |
| `keepalive` | — | раз в 15 с, даже если поток не простаивает |

`entity` ∈ `plan`, `comment`, `pantry`, `manual`, `override`, `purchase`,
`prefs`, `member_prefs`, `proposal`. `key` — `id` строки, а для `override` и
`purchase` — `{week, product_key}`. События с `week`, отличной от недели
потока, не отправляются.

**Сервер.**

- Каждая транзакция изменения вызывает
  `pg_notify('food', '{"ws":…,"e":…,"key":…,"week":…,"op":…}')` в той же
  транзакции: PostgreSQL доставляет уведомление только после коммита. Нагрузка
  — только ключи (лимит NOTIFY — 8 КБ). Каскадные изменения (пересчёт
  `leftover`) отправляют своё уведомление на каждую строку.
- На каждой реплике хаб (`stream.go`) держит отдельное соединение
  `pgx.Connect` (не из пула) с `LISTEN food` и сам переподключается: задачи
  `app.Runner` не перезапускает.
- `change` с `op = upsert` перечитывает текущую строку из базы. Повтор или
  перестановка уведомлений безвредны: клиент получает последнее состояние.
- **Порядок подключения без окна потерь:** подписчик регистрируется в хабе и
  копит уведомления → снимок читается через `store.InTxOptions` с
  `REPEATABLE READ` → `snapshot` → накопленные `change`. Повторы безвредны по
  правилу выше.
- `pgx.Connect` берёт параметры из `store.Pool().Config().ConnConfig`.
- **Когда сервер не уверен, что ничего не потерял** — слушатель
  переподключался к базе, или очередь потока превысила 256 событий, — он
  закрывает поток. Клиент переподключается и получает новый снимок.
- Права проверяются при подключении (`RequireApp`). Хук `OnMemberRemoved`
  (§1) удаляет `food_member_prefs` и `food_recipe_feedback` ушедшего (его
  оценки и «больше не предлагать» перестают действовать), отправляет
  `pg_notify` с `e = member_removed`, и хаб закрывает потоки этого участника. Сессия проверяется на каждом `keepalive`: истекла или
  отозвана — поток закрывается, клиент обновляет токен и переподключается.
- Обработчик в пакете `httpapi` на `apiMux`, внутри `sessionMiddleware`;
  сбрасывает буфер через `http.NewResponseController(w).Flush()`: обёртка
  логирования не реализует `Flusher`, но отдаёт исходный writer через
  `Unwrap`, поэтому `Flush` в неё добавлять не нужно; заголовки `Cache-Control: no-store`,
  `X-Accel-Buffering: no`. У `http.Server` нет `WriteTimeout`, так что
  поток не обрывается; в журнале запрос появится при отключении.

**Присутствие.** Поток открыт — участник «в модуле». Хаб пишет
`food_presence.last_seen = now()` (время базы) при подключении, затем раз в
30 с, и отправляет `pg_notify` с `e = presence` при подключении и
отключении, а также рассылает `presence` своим потокам каждые 30 с вместе с
обновлением. «В модуле» — `last_seen` не старше 75 с: так участник с упавшей
реплики пропадает из списка без отключения. Таблица нужна, потому что снимок на одной реплике
должен знать о подписчиках других.

**Клиент.** Поток читается через `fetch` и `ReadableStream`, а не
`EventSource`: в Telegram сессия передаётся заголовком `Authorization`, его
`EventSource` не умеет. Заголовок и обновление токена — через
`getSessionToken` и `refreshSessionToken` из `web/src/auth/session` (не через
middleware `openapi-fetch`, который не работает с потоком). Поток открыт,
пока открыт экран модуля; при уходе в фон закрывается. Сторожевой таймер:
если 45 с (три пропущенных `keepalive`) не пришло ни одного события, клиент
сам обрывает поток и переподключается — так ловится «зависшее» соединение,
которое прокси или мобильная сеть не закрыли. Обрыв — переподключение с
отступом 1, 2, 5, 10 с. `snapshot` заменяет кэш
react-query, `change` обновляет точечно. Мутации идут обычными запросами, их
ответы обновляют кэш сразу.

**Нагрузка.** Одно изменение — одно уведомление и по одному чтению строки на
каждый открытый поток этого пространства (2–4). Соединения на реплику — §14.

### Одновременные изменения

| Вид операции | Где | Как |
|---|---|---|
| изменение количества | «Дома», ручные строки | `adjust {delta, op_id}`, атомарно `qty = greatest(0, qty + delta)`, при 0 у «Дома» `level = out`, — как запрос `AdjustCraftInventoryQty` за сервисным `Adjust` «Склада». Два «+1» дают +2. |
| установка состояния | «куплено», уровень «Дома» | `set {value, op_id}`, без версии. |
| правка записи плана | план | с `version`; устаревшая → `409 conflict` с текущей строкой. Клиент показывает свежую строку, человек повторяет действие сам. |
| правка настроек | `food_prefs`, свои предпочтения | `PATCH` по полям, последняя запись побеждает. |

`op_id` принимают: «куплено», уровень и количество «Дома», добавление и
количество ручной строки. Создание строки («Дома», ручная строка) берёт `id`
от клиента (UUID, созданный при постановке в очередь): повтор находит строку
по нему. Повтор с тем же `op_id` ничего не меняет и
отвечает текущим состоянием строки (`food_applied_ops`). Офлайн-очередь клиента копит только эти операции;
записи старше 7 дней клиент отбрасывает с сообщением, а сервер раз в час
удаляет `food_applied_ops` старше 8 дней.
`adjust`, `set` и `PATCH` по несуществующему id отвечают `404 row_deleted` и
ничего не создают; клиент показывает «строка удалена».

**Замена и удаление записи `cook`.** Связанные `leftover` становятся
записями `cook` со своими порциями (`servings` пространства). Смена порций
записи `cook` пересчитывает связанные `leftover` в той же транзакции.

## 7. Голос и агент

### Доступ агента

| Область | Что даёт |
|---|---|
| `food:read` | все `food_*` на чтение |
| `food:propose` | `food_propose` — создать предложение |

MCP принимает персональные токены и OAuth-токены (`cv_oat_…`, `internal/mcpserver/server.go`); `oauthserver` выдаёт любую область из `auth.Scopes`, поэтому новые области доступны обоим видам токенов без изменений кода.

Прямых изменений через MCP в первом выпуске нет. Любой агент — Hermes,
Claude Code и другие — меняет данные только через предложение, а применить
или отклонить его может только человек: в WebApp или кнопкой в боте. Так
правило «изменения агента — только после подтверждения» проверяется
областями токена, а не текстом скилла.

### Голосовая просьба (WebApp)

```text
WebApp ─ JSON {audio_base64+mime | text, screen, week, recipe_id?, step?} ─► POST /api/v1/workspaces/{id}/food/voice
                    │
                    ├─► STT: POST {FOOD_STT_BASE_URL}/v1/audio/transcriptions (language=ru) → текст,
                    │     либо протокол Wyoming (TCP, `FOOD_STT_PROTOCOL=wyoming`):
                    │     audio-start/audio-chunk/audio-stop, ответ — transcript-chunk + transcript
                    │     ─► клиенту событие transcript
                    │
                    ├─► LLM: POST {FOOD_AGENT_BASE_URL}/v1/chat/completions
                    │     system: роль, правила, словарь операций, запрет выходить за модуль
                    │     user:   текст; кто говорит; экран; снимок контекста:
                    │             неделя на экране, «Дома», «Купить», предпочтения говорящего,
                    │             комментарии недели, по 3 кандидата подборщика на каждый слот недели;
                    │             не больше 12 тыс. токенов: сверх — урезаются кандидаты, затем «Дома»
                    │     ответ:  вызов инструмента submit_proposal { reply, ops[], memories[] }
                    │
                    ├─► проверка ops (ниже) ─► food_proposals(pending) от имени говорящего
                    │     ─► клиенту событие proposal
                    │
Применить ─► POST /food/proposals/{pid}/apply ─► одна транзакция ─► второй участник получает change в потоке
```

- Запрос — JSON, а не multipart: `sessionMiddleware` отвергает изменяющие
  запросы cookie-сессии не в `application/json`. Одноразовый путь: аудио
  до 60 с и 2 МБ до кодирования; WebApp записывает PCM16 через WebAudio (ресамплинг в
  16000 Гц монооборот) и шлёт WAV одним запросом либо потоком (ниже).
  `webm/opus` из `MediaRecorder` по-прежнему принимает путь OpenAI-STT.
- **Потоковый голос** (`POST /food/voice/stream`, версия 2 — сегментация
  по тишине): тело запроса — сырой PCM16LE моно 16000 Гц потоком
  (`audio/L16; rate=16000; channels=1`), EOF завершает фразу; экранный
  контекст — query-параметры. Кластерный STT (wyoming-gigaam) буферизует
  всё аудио до `audio-stop`, транскрибирует целиком и **не шлёт partials
  во время речи**, поэтому живые слова даёт сегментация на сервере:
  поток режется на кадры по 100 мс (3200 байт), энергетический VAD
  (RMS кадра ≥ 0.02 полной шкалы — речь) открывает высказывание, 500 мс
  тишины после речи его закрывают (хвост тишины входит в аудио сегмента),
  кусочки короче 300 мс речи (клики) отбрасываются. **Принудительная
  сегментация:** высказывание без паузы дополнительно режется ровно после
  80 кадров речи (8 с) на границе кадра (`MaxSegmentSpeechFrames`) — без неё
  непрерывная фраза в 35 с без паузы ≥500 мс уходила одним сегментом, его
  longform-инференс превышал клиентский тайм-аут и расшифровка терялась
  целиком (прод, 2026-12-14); нарезка посреди слова возможна и принята:
  следующий сегмент начинается со следующего речевого кадра. Каждое высказывание
  идёт отдельным Wyoming-соединением (`audio-start` → кадры по мере
  поступления, начиная с 300 мс речи → `audio-stop` → финальный
  `transcript`); серверный сегментер — чистая машина состояний
  (`voice_segment.go`), покрыта юнит-тестами на синтетическом PCM.
  Ответ — `application/x-ndjson`: `partial {text}` — **кумулятивный**
  текст после каждого сегмента (и внутри сегмента при движке с
  `transcript-chunk`), `transcript {text}` (полная, после EOF загрузки),
  `reply_delta {text}` (поток ответа агента, поле `reply` JSON-режима;
  недостоверный кусок просто пропускается — авторитетен `done`),
  `done {outcome}` (тот же исход, что у одноразового пути) и
  `error {code}`. Проверка предложения та же; при ошибке валидации
  ничего не пишется. Клиент завершает запись сам: большая кнопка микрофона
  (повторное нажатие) либо авто-стоп после 2 с тишины (фронтенд-VAD по
  захваченным кадрам; до первой речи не срабатывает) — сервер доводит хвост
  и уходит в агентную фазу («Думаю»). Лимита длительности у говорящего нет:
  таймер шторки показывает только прошедшее время. Деградация: STT без стриминга —
  та же сегментация по буферу и один вызов `TranscribeUtterance` на
  сегмент; чат без SSE — одноразовый `Complete` и `done` без дельт (или
  одна извлечённая дельта); браузер без потоковой загрузки `fetch` —
  прежний одноразовый `POST /food/voice` целиком (у него прежний лимит
  60 с / 2 МБ).
- **Шторка голоса (LiveKit, единственный голосовой транспорт)**: полноэкранный
  чат-лист поверх одной LiveKit-комнаты. Браузер запрашивает
  `POST /food/voice/livekit`, подключается официальным `livekit-client`
  (ленивая загрузка), публикует микрофон, играет удалённый звук агента и
  обменивается событиями диалога по LiveKit data-каналам (`cublyverse.food.voice`
  от агента, `cublyverse.food.voice.client` от браузера). В ленте — живые
  `transcript_partial`/`transcript_final` в пузыре пользователя, потоковый текст
  ответа, сворачиваемый блок «Размышления» (`reasoning`, в TTS не попадает),
  строки шагов инструментов и карточки предложений с редактированием и
  подтверждением (A2UI/виджеты). Текстовый ввод всегда доступен; большая
  кнопка микрофона включает/выключает микрофон, а во время хода агента
  прерывает его (`cancel`, уже пришедшие пузыри остаются). Закрытие листа
  останавливает микрофон, отцепляет аудио и отключает комнату; ошибки
  подключения/микрофона показываются русским текстом с «Повторить», при
  отказе микрофона чат остаётся доступен текстом. Звук разблокируется по
  жесту (`room.startAudio()`), при блокировке автовоспроизведения есть
  «Включить звук». Старый WebSocket-диалог `GET /food/voice/ws` удалён.
  Telegram Desktop на Linux (WebKitGTK) подменяет в Mini App
  `RTCPeerConnection`, `navigator.mediaDevices`, `getUserMedia` и
  `AudioContext` на `undefined`, поэтому LiveKit/микрофон там технически
  невозможны; WebApp проверяет это до запроса комнатного токена, не спамит
  `POST /voice/livekit` и показывает русское объяснение с кнопкой «Открыть в
  браузере» (через `Telegram.WebApp.openLink` в системный браузер). На
  телефоне и в Firefox/Chrome голос работает как раньше.
- **LiveKit-сессия и токен диалога (`POST /food/voice/livekit`)**: при
  настроенных `LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET` и
  настроенном агенте (`features.livekit_voice` в `GET /me`) сервер проверяет
  членство в пространстве и контекст экрана (`screen`, `week`; пустая неделя —
  текущая неделя пространства), открывает диалоговую сессию (история в памяти
  до 10 минут простоя, не больше трёх диалогов на пользователя — старейший
  вытесняется) и минтит стандартный HS256 JWT LiveKit (iss — API key, sub — id
  пользователя, exp/nbf — около 10 минут, `video` с `roomJoin`, `room`,
  `canPublish`, `canSubscribe`, `canPublishData`) на уникальную комнату
  `cublyverse-<workspace>-<uuid>`. В `roomConfig.agents` едет
  `[{agentName, metadata}]`, где `metadata` — JSON
  `{workspace_id, screen, week, dialog_id, dialog_token}`; `dialog_token` —
  случайный одноразовый секрет именно этого диалога, им воркер
  аутентифицируется на внутреннем HTTP-мосте. Ответ
  `{url, token, room, identity, expires_at}`; API key и секрет никогда не
  возвращаются. Воркер `ml/voice` (`livekit_worker.py` в контейнере
  `wyoming-voice`): локальный GigaAM Wyoming STT получает PCM16 16 кГц,
  режет поток тем же сегментером (RMS ≥ 0.02, хвост 500 мс, минимум 300 мс,
  принудительная нарезка 8 с) и шлёт `transcript-chunk` partials и финал в
  комнату; финальный текст уходит в `POST /internal/food/voice/turn`,
  сервер стримит NDJSON AG-UI-события (тот же диалоговый сервис и модель, что
  раньше), воркер пересылает их в комнату. Озвучивается только последний
  видимый текст ответа через локальный Silero TTS (потоково, без
  размышлений и без JSON-блока предложения); речь пользователя прерывает
  TTS и активный ход (`barge-in`). Пока идёт синтез и проигрывание ответа
  (до `AudioSource.wait_for_playout()` плюс 1 с хвоста), воркер полностью
  гейтит микрофонный STT и сбрасывает незавершённый сегмент — эхо из
  колонок не превращается в новую реплику пользователя; браузерный захват
  дополнительно запрашивает `echoCancellation`, `noiseSuppression`,
  `autoGainControl`. Принятие/отклонение/правка карточки и текстовые
  реплики идут с data-канала в
  `POST /internal/food/voice/resolve`/`turn`. При закрытии комнаты воркер
  зовёт `POST /internal/food/voice/close`. Внутренние маршруты не входят в
  публичный OpenAPI и без валидного `dialog_token` отвечают `401`.
- **Правка предложения голосом**: если в диалоге есть непринятая карточка,
  следующий ход получает эфемерный контекст с её `ops`/`memories`; модель
  может создать исправленное предложение, старая карточка при этом
  отклоняется и клиенту приходит `proposal_resolved` со статусом
  `superseded` перед новым `proposal`. Разрешение карточки (кнопкой или
  голосом) записывается в историю диалога.
- **Совместимость HTTP-голоса**: `POST /food/voice` и `POST /food/voice/stream`
  остаются в API как прежние HTTP-точки (одноразовый/потоковый голос без
  WebSocket), но WebApp их больше не использует; основной и единственный
  голосовой UX — LiveKit-комната выше.
- **События диалога — подмножество AG-UI** (те же имена и поля, без
  библиотеки): `RUN_STARTED`, `TEXT_MESSAGE_START`/`CONTENT`/`END`
  (текст ассистента потоком), `TOOL_CALL_START`/`END`, `CUSTOM` с
  именами `transcript_partial`, `transcript_final`, `reasoning` (дельты
  размышлений — только если провайдер шлёт `reasoning`/
  `reasoning_content` в потоке; иначе блока «Размышления» нет),
  `proposal` (карточка в форме `GET /proposals/{pid}`),
  `proposal_resolved`, `proposal_error`, затем `RUN_FINISHED` или
  `RUN_ERROR` (`message` + голосовой `code`). Клиент незнакомые события
  игнорирует.
- **Модель и инструменты диалога.** Сервис обращается к
  OpenAI-совместимому `POST /v1/chat/completions` с `stream: true`;
  ответ — обычный потоковый текст; рассуждения форвардятся только если
  провайдер их стримит. Протокол инструментов задаёт `FOOD_AGENT_TOOLS`
  (`text` по умолчанию | `openai`, §8): шлюз Hermes клиентские OpenAI
  `tools` игнорирует (проверено на живом `/p/food`: с
  `tool_choice:"required"` приходит обычный текст вида
  `get_weather(location="Paris")`, а не `tool_calls`), а стрим текста
  пробрасывает, поэтому режимом по умолчанию идёт текстовый протокол.
  Если шлюз всё же пришлёт в текстовом режиме структурный `tool_calls`
  (например, серверный toolset модели) или ответ только с `reasoning` без
  текста, сервер выполняет такие вызовы тем же путём, что и fence-блоки,
  а на пустой ответ один раз переспрашивает служебной репликой.
  В режиме `openai` инструменты `food_*` передаются как обычные OpenAI
  `tools` и выполняются нашим сервисом (`voice_tools.go`, один реестр;
  новый инструмент — одна запись): чтение зеркалит MCP
  (`food_recipe_search/get`, `food_plan_get/suggest`,
  `food_pantry_list`, `food_shopping_list`, `food_prefs_get`) с
  компактными ответами (id, названия, количества, лимиты строк), а
  `food_propose` строго валидирует операции ровно как прежний
  `submit_proposal` и кладёт pending-предложение. Поиск рецептов умеет
  критерии для перестройки словами: тип блюда, обязательные/запрещённые
  продукты (по справочнику или по тексту строк) и границы клетчатки,
  белков и килокалорий на порцию (неизвестное питание границу не
  проходит). Пожелания семьи `planner_instructions` агент получает в
  обоих протоколах (снимок и `food_prefs_get`) и учитывает при выборе;
  строгие барьеры (аллергии, «не ем», лимиты времени) они не ослабляют.
  На экране недели есть поле «Что изменить?» (текст или диктовка в ту же
  шторку): «мне не нравится, что два супа подряд, убери гречку в среду»
  агент разбирает инструментами выше. Целиком день перестраивает
  `food_plan_regenerate_day` (голос и MCP с областью `food:propose`):
  детерминированный подборщик всухую пересобирает день (агента-планировщика
  не вызывает; пожелания семьи агент учитывает сам, ставя слоты через
  `food_propose`) и создаёт
  pending-предложение из `plan.set` с `expect_recipe_id` стоящих блюд —
  новой операции не появляется, применение и откат по `plan_changed` те
  же, а вернуть заменённое блюдо можно одним тапом по готовым вариантам
  слота (§4). Набор инструментов —
  подмножество по экрану, стабильное в течение диалога (префиксный
  кэш), системный промпт стабилен по экрану; снимок контекста в диалог
  не кладётся — модель дотягивает нужное инструментами. Ошибка
  валидации `food_propose` возвращается модели результатом инструмента
  (раунд коррекции вместо прежнего переотправления JSON).
  «Дома» — исключение из подтверждения: `food_pantry_update` (в режиме
  `text` — блок ` ```pantry {…}` `) пишет сразу и отменяется с карточки
  (`food_pantry_batches`, `docs/FEATURES.md`); в MCP его нет.
  В режиме `text` модель не получает OpenAI-инструментов и отвечает
  только текстом, а инструменты зовёт огороженными блоками:
  ` ```search {"queries":[…]}` ` выполняет тот же критериальный поиск
  (`SearchRecipes`), что и `food_recipe_search`, а
  ` ```regenerate {"day":"…"}` ` — ту же пересборку дня
  (`ProposeRegenerateDay`), что и `food_plan_regenerate_day`. Блоки
  вырезаются из видимого потокового текста, их результаты возвращаются
  модели эфемерными сообщениями хода (в историю не пишутся) в цикле не
  больше 4 раундов инструментов и с урезанием суммарного результата;
  строка хода «Ищу рецепты…»/«Перестраиваю день» идёт из событий
  `TOOL_CALL_*`, битые блоки возвращаются модели ошибкой для
  исправления, а не показываются человеку. Стабильная по экрану
  системная подсказка несёт инструкции и начальный снимок контекста
  (`voice_snapshot.go`: план, «Дома», «Купить», кандидаты, предпочтения;
  бюджет и урезание — те же), а изменившийся снимок приходит в реплике
  пользователя текущего хода и в историю не пишется (не
  переотправляется в следующих ходах).
  Изменения модель прикладывает последним блоком
  ` ```proposal {"ops":[…],"memories":[…]} ``` ` — ровно словарь
  операций `agent/submit_proposal.go`. Сервис вырезает блок из
  потокового видимого текста (фильтр `voice_proposal_fence.go` держит
  частичные ограждения на границах чанков; текст до и после блока
  остаётся), валидирует JSON тем же `CreateProposal` и при успехе шлёт
  `proposal`. Ошибка валидации уходит модели точным текстом ошибки в
  один корректирующий раунд (как одноразовый голос); битый JSON,
  два блока или незакрытое ограждение — видимая русская пометка
  «ничего не записано», сырой JSON в чат не попадает. Без SSE
  провайдер деградирует в одноразовый `Complete` с теми же событиями.
  Ничего не записывается, пока человек не подтвердит кнопкой: правки
  карточки (количества, удаление строк, выбор операций) применяются
  локально, принятый список уходит серверу, и сервер валидирует его
  заново — неизменённый список применяет сохранённое предложение,
  отредактированный заменяет содержимое того же предложения в той же
  транзакции, что и применяет: `id` не меняется, и карточка дальше
  показывает итог и даёт «Вернуть». Неудачное применение оставляет
  предложение ожидающим и нетронутым.
- **Шторка голоса (LiveKit-чат):** полноэкранный лист-чат с орбом и
  кнопкой микрофона; реплики идут по LiveKit data-каналам и внутреннему
  мосту, а не по WebSocket. Живые partial-расшифровки — в пузыре
  пользователя, завершённые реплики остаются пузырями, инструменты — строки
  статуса, размышления — сворачиваемый блок «Размышления» (озвучивается
  только финальный ответ), карточки предложений — редактируемые (степперы ±
  и × у строк «Купить»/«Дома», бейджи количеств, кнопка с глаголом действия
  для отмеченных строк и «Не надо»; после ответа карточка остаётся с итогом).
  Кнопка микрофона остаётся открытой для
  следующей реплики, текстовый ввод доступен всегда; речь пользователя
  прерывает активный ход и озвучку. `POST /food/voice/stream` и
  `POST /food/voice` остаются серверной HTTP-совместимостью и WebApp больше
  не используются.
- Стриминг шлюза Hermes (`stream=true` на `/p/food`) пробрасывает дельты
  content; reasoning/tool-дельты форвардятся как есть, если придут, —
  на пробах reasoning_content не наблюдался, и клиент их не выдумывает.
  Клиентские OpenAI `tools` Hermes не пробрасывает (живая проба
  2026-12-15: с `tools` и `tool_choice:"required"` ответ — обычный текст
  вызовом функции по-человечески, без `tool_calls`), поэтому боевой
  диалог по умолчанию идёт текстовым протоколом выше.
  Тулы (`toolsets`) профиля `api_server` для food-профиля пусты по
  проекту: JSON-задачам нельзя жечь ходы в заблокированное исполнение
  кода (проба: markup-вызов падал с 40–90 тыс. токенов и 30–120 с до
  опустошения против 4–6 тыс. и 12–20 с после).
- Hermes в чате пользуется MCP с токеном пользователя (`food:read`,
  `food:propose`) и создаёт предложения через `food_propose`.
- Лимит считает попытки, а не предложения: до вызова STT пишется строка
  `food_rate_events (kind = voice)`; больше 30 за час — `rate_limited`. Один
  запрос пользователя одновременно: обработчик берёт
  `pg_try_advisory_lock(<класс food_voice>, hashtext(user_id))` на
  удерживаемом соединении; занято — `rate_limited`. Совпадение 32-битного
  хэша у двух пользователей даст ложный `rate_limited` — риск принят. Тайм-ауты: STT — `FOOD_STT_TIMEOUT` (по умолчанию 120 с, одноразовый запрос ограничен им целиком — прежние 30 с теряли longform-инференс длинного сегмента, прод 2026-12-14), LLM 25 с. Wyoming-стриминг: idle-порог тишины между событиями `transcript` — `max(FOOD_STT_TIMEOUT, 60 с)`, обновляется каждым событием и каждой записью аудио-кадра (движки вроде gigaam молчат, пока идёт речь, и финальная расшифровка после audio-stop не должна упираться в одноразовый бюджет; ожидание финального текста сегмента ограничено этим же idle-порогом, т.е. минимум 60 с на сегмент — при сегментах ≤8 с речи инференс занимает секунды, и порог остаётся лишь страховочной границей медленного движка). Общий контекст стрима — 900 с в HTTP-хэндлере: жёсткая страховочная граница против зависшего потока, не лимит речи (потоковый путь длительности не ограничивает; одноразовый `POST /voice` прежний — 60 с / 2 МБ); ответ агента внутри стрима — своим тайм-аутом клиента чата. Хэндлер стрима включает full-duplex (`ResponseController.EnableFullDuplex`), иначе net/http дренирует непрочитанное тело запроса перед заголовками ответа, и первый partial не дошёл бы до говорящего клиента.
- Предложений в статусе `pending` — не больше 20 на автора; `food_propose`
  сверх этого отвечает ошибкой.
- Аудио не сохраняется. Расшифровка хранится в предложении до `purge_at`
  (30 дней).

### Операции предложения

```text
plan.set        { day, slot, recipe_id, servings?, cook_mode?, expect_recipe_id }   expect_recipe_id: что было в слоте (null — пусто)
plan.clear      { day, slot, expect_recipe_id }
shop.add        { week, name, ingredient_id?, qty?, unit? }                        новая ручная строка (week — legacy, список один на пространство)
shop.set_qty    { week, product_key, qty, unit }                                    правка итога строки (week — legacy)
shop.hide       { week, product_key }                                              (week — legacy)
pantry.upsert   { name, ingredient_id?, qty?, unit?, level, location, expires_on? }
pantry.level    { pantry_id, level }
feedback.set    { recipe_id, stars?, never_suggest?, reason? }
```

`pantry.upsert` ищет строку по `(ingredient_id, location)`, а без
`ingredient_id` — по `(нормализованное name, location)`; несколько совпадений
— берётся изменённая последней. Найдена — `qty`, `level`, `expires_on`
заменяются; нет — создаётся. Перед сохранением количество, случайно
оказавшееся в `name` («морковь 3 шт», «Картофель 3шт (x1)»), переносится в
`qty` и `unit`, а `name` остаётся названием продукта; это же применяется при
чтении старых предложений.

`memories` — заметки предпочтений говорящего для `food_member_prefs.notes`.
`feedback.set` пишет оценку говорящего (автора предложения).

`shop.add`, `shop.set_qty` и `pantry.upsert` с `qty` без `unit` получают
единицу продукта при создании предложения (§2, «Единица продукта по
умолчанию»), так что экран подтверждения показывает то, что будет записано.

**Проверка** при создании и повторно при применении: каждая операция — из
списка выше; все id существуют и принадлежат пространству (или каталогу для
`recipe_id`); рецепт проходит проверку аллергенов (§4) без возможности
обхода; не больше 48 операций (целая неделя перестройки — 15–21 `plan.set` — влезает с запасом и для snack/покупок). Любое нарушение отклоняет всё предложение.
Операции — тонкая обёртка над методами сервиса, своих правил доступа у них
нет.

**Экран подтверждения** показывает все операции списком «было → стало»,
включая оценки и каждую заметку `memories` отдельной строкой с галочкой.

**Применение.** Любой участник пространства в WebApp; в боте — только автор
(§8).

- Сначала атомарная смена статуса: строка обновляется, только если
  предложение `pending` и `apply_until` не прошёл, — двойное нажатие или два
  участника не применят дважды.
- Затем в той же транзакции повторная проверка и операции через методы
  сервиса. `plan.set` и `plan.clear` читают текущую запись слота в
  транзакции, сравнивают её с `expect_recipe_id` и передают сервису её
  текущий `version`; слот изменился — `409 {code: plan_changed, op_index}`.
  `shop.set_qty` и `shop.hide` для `product_key`, которого нет в текущем
  единый список «Купить», — `409 {code: shop_changed, op_index}`.
- `shop.hide` убирает продукт из списка: удаляются его строки и правка
  количества. Скрытых строк, которые можно «показать», в списке нет.
- Любая ошибка откатывает всё, включая смену статуса: предложение остаётся
  `pending`, в `error` записывается причина, клиент её показывает.
- Тело запроса: `{skip_memories: [номера]}`. **Личная часть** —
  `memories` и `feedback.set` — относится к говорящему. Применяет он сам —
  выполняется вместе со всем (`personal_status = applied`, или `none`, если
  её нет). Применяет другой — общая часть выполняется, `status = applied`,
  `personal_status = pending`. Говорящий видит в WebApp «подтвердите заметки»
  и вызывает `POST /proposals/{pid}/apply-personal {skip_memories}`: только
  автор, атомарно `pending → applied` при `apply_until > now()`. Отклонить —
  `dropped`. Просроченная личная часть и личная часть ушедшего из
  пространства автора становятся `dropped`.
- Авторство изменений (`updated_by`, `added_by`, `bought_by`) — тот, кто
  применил.
- **Отмена** (`POST /proposals/{pid}/undo`). Применение в той же транзакции
  записывает в `undo` каждую изменённую строку: что было и что стало. Отмена
  идёт по записи с конца и возвращает строку, только пока она выглядит так,
  как её оставило применение; изменённую после не трогает и называет в
  ответе, как отмена пакета «Дома». Строка «Купить», добавленная
  `shop.add`, удаляется, а прежние строки того же продукта остаются, поэтому
  количество снова прежнее; снятые при этом правка количества и отметка
  «куплено» возвращаются. `shop.hide` не возвращает продукт, который за это
  время добавили снова (дублей не будет). Общую часть отменяет любой
  участник, заметки и оценки — только автор своим нажатием. Повторная отмена
  ничего не меняет. Предложения, применённые до миграции 00065, не
  отменяются.
- Карточка после ответа остаётся и называет итог (DESIGN_CODE §6): вопрос
  («Добавить в покупки?»), итог («Добавлено в покупки», «Не добавлено»,
  «Возвращено, как было», «Предложение устарело»). Состояние берётся с
  сервера, ассистент до ответа человека не говорит, что сделано.
- `apply_until` — 48 часов. Задача под advisory lock раз в час переводит
  просроченные `pending` в `expired`, просроченную личную часть — в
  `dropped`, и удаляет расшифровки после `purge_at`. Предложение ушедшего
  автора остальные участники применить могут, личная часть отбрасывается.

### Приватность

Аудио уходит в сервис распознавания, а расшифровка, предпочтения, аллергии и
комментарии недели — в LLM. Адреса обоих задаёт владелец инсталляции; если
это облачный сервис, данные семьи уходят ему. Аудио нигде не сохраняется;
расшифровка хранится 30 дней. В журнал сервера пишутся только длительность,
статус и число операций, без текста запросов и ответов.

### «Шеф» в режиме готовки — договорённость до F0-1

Решение по технологии принимается по результатам прототипа F0-1. Критерии:
слово активации распознаётся в ≥ 90 % случаев при шуме кухни около 60 дБ,
ложных срабатываний не больше одного за 10 минут, загрузка ≤ 50 МБ, микрофон
доступен в WebView Telegram на iOS и Android. Не выполнено — в режиме готовки
остаётся кнопка микрофона, которая работает как голосовая просьба выше.

Если критерии выполнены, обязательно (запасной вариант с кнопкой этого не
даёт: команды там идут через сервер):

- микрофон включается только в режиме готовки и только с разрешения,
  индикатор виден всегда;
- слово «шеф» и команды («дальше», «назад», «повтори», «таймер на N минут»,
  «<ингредиент> сколько») распознаются на устройстве и выполняются без сети;
- аудио покидает устройство только после слова «шеф» и только для свободной
  фразы: она уходит в `POST /food/voice` с `screen = cook`, id рецепта и шага;
- модель грузится лениво при первом входе в готовку, вне JS-чанка модуля, и
  не входит в его бюджет размера.

Детали (захват, буфер, библиотеки) — в F0-1 и F9-6.

## 8. Бот, уведомления, настройки

- **Кнопки предложений** — действия `food.apply`, `food.reject` (payload — id
  предложения), `food.open`; TTL 48 часов задаётся в `unibot.Action` явно
  (по умолчанию 24 ч), и `PrincipalID` автора — без него `unibot` не
  ограничит, кто нажимает. Кнопки получает только автор предложения: владелец
  токена, от имени которого агент вызвал `food_propose`. Голосовые
  предложения из WebApp в бот не дублируются — человек уже на экране
  подтверждения. В Matrix действия — реакции и опросы `unibot`, в Telegram —
  кнопки. Текст сообщения — `reply` агента и список «было → стало»:
  первые 10 операций, дальше «и ещё N» с кнопкой «Открыть»; заметки —
  числом («+2 заметки»). Остальные участники видят предложение в WebApp:
  только операции «было → стало», без расшифровки и строк «Запомню» автора.
- **Ссылки на рецепты (после выпуска, F9-7)**: фича регистрирует текстовый обработчик в цепочке
  `bot.Router` перед обычным ответом. Сообщение ровно с одной ссылкой
  `http(s)` импортирует рецепт (правила §3). Пространство выбирается через
  `workspace.Service.List(ctx, user, AppFood)`: одно — оно; несколько —
  личное, если оно есть, иначе бот спрашивает кнопками; ни одного — «Создайте
  пространство «Покушать» в приложении». Ответ — название и кнопка «Открыть»; нет рецепта —
  «не нашёл рецепт по ссылке». Остальные сообщения идут дальше по цепочке.
- **Голосовые сообщения боту** (FR-VOICE-2): адаптеры `unibot` скачивают
  голосовые и аудио-вложения в `IncomingMessage.Audio` — Telegram `voice` и
  `audio` через `getFile`, Matrix `m.audio` и аудио-`m.file` (зашифрованные
  медиафайлы расшифровываются тем же крипто-клиентом). Общий предел —
  `unibot.MaxIncomingAudioBytes` (2 МБ): больший файл приходит как
  `Audio.TooLarge` без данных. `bot.Router.Message(handler)` передаёт
  сообщение без команды цепочке обработчиков до `Fallback`; фича `food` берёт
  голосовое сообщение, выбирает личное пространство «Покушать» (иначе первое
  доступное; пространства нет — «Создайте пространство «Покушать» в
  приложении.») и вызывает `Service.VoiceBot` → тот же `Service.Voice` с
  экраном `chat`: намерение выводится из формулировки. При
  `FOOD_STT_PROTOCOL=wyoming` сжатое аудио (OGG/Opus Telegram/Matrix,
  WebM/Opus) декодируется `ffmpeg` в PCM16 16 кГц моно (пакет `ffmpeg` есть
  в образе `deploy/Dockerfile`); дольше 60 секунд — `too_long`. Протокол
  `openai` получает исходный контейнер как есть. Ответ бота — «Вы сказали: …»
  с расшифровкой, затем карточка предложения с теми же кнопками `food.apply`/
  `food.reject`/`food.open` (TTL 48 ч, `PrincipalID` автора) и строками
  «было → стало»; без изменений — только ответ агента. На время обработки
  голосового бот показывает статус «пишет…»: Telegram `sendChatAction`
  (`action: typing`), Matrix `m.typing` (`PUT /rooms/{roomId}/typing/{userId}`),
  `Context.StartTyping` обновляет его каждые 4 секунды до ответа и снимает
  перед отправкой (Matrix — `typing: false`; действие Telegram истекает само).
  Лимиты те же, что у голоса WebApp (30 попыток в час, одно ожидающее
  предложение на автора, до 60 секунд и 2 МБ); аудио нигде не хранится.
  Обработчик бота по умолчанию живёт 5 минут (`BOT_HANDLER_TIMEOUT`), чтобы
  уложить STT и агента.
  Голосовые предложения из WebApp по-прежнему не дублируются в бот: человек
  уже на экране подтверждения.
- **Уведомления** (FR-NOTIFY-1, 2). Задача раз в 5 минут под advisory lock
  находит участников, у которых в `food_prefs.timezone` наступило время из
  `notify`, и для которых нет строки в `food_notifications_sent` за эту
  дату (`for_date` — местная дата). День и время задаёт участник
  (по умолчанию — воскресенье 18:00).
  - Еженедельное — про следующую неделю (начинается со следующего
    понедельника): «План на неделю готов, в покупках N позиций», где N —
    строки «Купить» без покупки и не скрытые; кнопка «Открыть». В плане той
    недели нет ни одной записи — не отправляется.
  - Утреннее: на сегодня нет записей — не отправляется. Блюда на сегодня и строки «Дома» с `location = freezer`, у
    которых `ingredient_id` совпадает с ингредиентами сегодняшних и завтрашних
    записей `cook` («достаньте из морозилки»).

  Время, прошедшее больше чем на 2 часа (простой сервера), пропускается с
  записью в `food_notifications_sent`. Оба уведомления идут через ту же очередь, что напоминания (по режиму
  доставки пользователя), с ключом на дату и сроком 2 часа.
- **Онбординг** — экран WebApp, который пишет `food_prefs` (в том числе
  пояс браузера) и `food_member_prefs`.

### Конфигурация

Обе внешние ручки OpenAI-совместимые; вместо Hermes можно подставить любой
сервис, а протокол инструментов диалога выбирается `FOOD_AGENT_TOOLS`
(`text` работает и там, где клиентские tools игнорируются).

| Переменная | Тип и умолчание | Назначение |
|---|---|---|
| `FOOD_STT_PROTOCOL` | `openai` \| `wyoming`, по умолчанию `openai` | Протокол распознавания: OpenAI-совместимый HTTP либо Wyoming (TCP). |
| `FOOD_STT_BASE_URL`, `FOOD_STT_API_KEY`, `FOOD_STT_MODEL` | строки, пусто | Распознавание, адрес без `/v1`. При `wyoming` адрес — `tcp://host:port` (например служба wyoming-gigaam), модель необязательна. |
| `FOOD_AGENT_BASE_URL`, `FOOD_AGENT_API_KEY`, `FOOD_AGENT_MODEL` | строки, пусто | Агент для голосовых просьб и ИИ-планировщика недели (§4). |
| `FOOD_AGENT_PLANNER_TIMEOUT` | длительность, `120s` | Таймаут одного вызова ИИ-планировщика: пачки большие, а базовая подсказка Hermes — ~16 тыс. токенов на вызов, поэтому 25 с голосового таймаута мало. |
| `FOOD_AGENT_TOOLS` | `auto` \| `text` \| `openai`, по умолчанию `auto` | Протокол инструментов голосового диалога (§7): `auto` — выбор по `/v1/capabilities` эндпоинта (Hermes → `text`, обычный провайдер → `openai`, неопределённо → `text`); `text` — обычный потоковый текст плюс блок ` ```proposal ` в конце ответа (контекст — снимок в системной подсказке, правки — только через предложение); `openai` — OpenAI-инструменты `food_*`, только для провайдеров, пробрасывающих клиентские tools. |
| `FOOD_ENRICH_MODEL` | строка, = `FOOD_AGENT_MODEL` | Модель для разметки шагов и справочника (та же ручка). |
| `FOOD_ENRICH_DAILY_LIMIT` | число, `500` | Сколько рецептов размечать в сутки. |
| `FOOD_IMPORT_SYNC` | `0`/`1`, `0` | Фоновая задача разбора неопознанных ингредиентов (F2-10). После выпуска — ещё и обновление каталога из sitemap сайтов (F2-3). |
| `FOOD_IMPORT_DELAY` | длительность, `2.5s` | **После выпуска** (F2-3). Пауза между запросами к сайту. Загрузке датасетов не нужна. |
| `FOOD_IMPORT_USER_AGENT` | строка, `CublyverseBot/1.0 (+<PUBLIC_BASE_URL>)` | **После выпуска** (F2-3). User-Agent обхода сайтов; владелец может заменить. |
| `LIVEKIT_URL` | строка (ws/wss), пусто | Публичный WebSocket-адрес LiveKit SFU (`wss://livekit.cubly.ru`); задаётся вместе с ключом и секретом. |
| `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET` | строки, пусто | API key и секрет LiveKit для подписи короткоживущих комнатных токенов; в журнал и ответы API не попадают. |
| `LIVEKIT_AGENT_NAME` | строка, `voice` | Имя агента LiveKit, которого сервер диспатчит в каждую новую комнату (`roomConfig.agents`). |

Голос доступен, если заданы ручки агента и LiveKit: `features.livekit_voice`
включается, когда заданы все три `LIVEKIT_*` (URL, ключ, секрет) и
`FOOD_AGENT_*`; `features.food_voice` по-прежнему отражает наличие STT и
агента для HTTP-совместимости, но WebApp показывает микрофон по
`livekit_voice`. Для Wyoming-моста модель распознавания не нужна — только
адрес локального сервера. Параметры сегментации LiveKit-воркера (§7: кадр
100 мс, порог RMS 0.02, хвост тишины 500 мс, минимум речи 300 мс,
принудительная нарезка после 80 кадров речи (8 с) без паузы) — константы
кода; тайм-ауты HTTP-голоса — `FOOD_STT_TIMEOUT` и тайм-аут агента.

## 9. MCP-инструменты

Аргумент `space` — как у `craft_*`. Даты — строки `YYYY-MM-DD`, пояс берётся
из `food_prefs.timezone`.

| Инструмент | Область | Что делает |
|---|---|---|
| `food_recipe_search` | read | Поиск по названию и продуктам, фильтры кухни, времени, посуды, ярлыков, «есть дома». |
| `food_recipe_get` | read | Рецепт целиком под заданные порции; небезопасный для кого-то из участников — с полем `unsafe_for`. |
| `food_plan_get` | read | План недели с ярлыками, комментариями и статусами. |
| `food_plan_suggest` | read | Кандидаты на слот или неделю с причинами; небезопасные не возвращаются (как и `food_recipe_search`). |
| `food_pantry_list` | read | «Дома». |
| `food_shopping_list` | read | Единый список «Купить» пространства (`week` — только неделя плана для подсказок `sources`). |
| `food_shopping_add` | propose | Добавить продукты в «Купить» сразу, без предложения. Число без единицы — в единице продукта; «молоко 2» в названии разбирается так же. |
| `food_shopping_mark` | propose | Поставить или снять отметку «куплено» по `product_key`, сразу. |
| `food_prefs_get` | read | Настройки пространства и предпочтения участников; чужие `notes` и `notify` не отдаются. |
| `food_propose` | propose | Создать предложение из операций §7. Ничего не применяет. |

Структуры аргументов и результатов — Go-типы с тегами `jsonschema`, как в
`internal/features/craft/mcp.go`. Каждый инструмент попадает в `docs/MCP.md`
(проверяется `make check`).

Скилл `skills/meal-planner/SKILL.md` (по образцу
`skills/warehouse-colors/SKILL.md`): нужны `food:read` и `food:propose`;
собирать неделю через `food_plan_suggest`, а не придумывать блюда; любые
изменения — одним `food_propose`; причины отказов — в `memories`; не трогать
то, о чём не просили.

## 10. HTTP API

Префикс `/api/v1/workspaces/{id}/food`. Только сессия пользователя (не PAT).
Схемы — в `api/openapi.yaml` в каждой стори.

| Метод и путь | Что |
|---|---|
| `GET /recipes?q=&cuisine=&max_min=&labels=&meal=&all_equipment=&have_min=&favorites_only=&rated_by_me=&mine=&cursor=` | Поиск (§13, «Поиск»); `mine=true` оставляет только рецепты пространства (без каталога), `favorites_only`, `rated_by_me` — избранное и оценённые; по умолчанию скрыты рецепты без нужной посуды (FR-CAT-6). |
| `GET /recipes/{rid}?servings=` | Карточка под порции, с долей «есть дома». |
| `POST /recipes/import` `{url}` | **После выпуска (F3-5).** Импорт по ссылке (§3). |
| `POST /recipes`, `PATCH /recipes/{rid}` | Свои рецепты; каталожный — `403`. Правка пересчитывает ингредиенты, `content_hash` и сбрасывает разметку. |
| `PUT /recipes/{rid}/feedback` | Своя оценка и причина. |
| `PUT /favorites/{rid}`, `DELETE /favorites/{rid}` | Избранное. |
| `GET /plan?week=` | План недели; у записи — КБЖУ на порцию (`kcal`, `protein`, `fat`, `carbs`, `null` без данных). |
| `PUT /plan/{day}/{slot}` `{recipe_id, servings?, cook_mode?, leftover_days?, version?, allow_allergen?}` | Поставить или заменить (с `version` при замене). Слот занят, а `version` не передан, — `409` с текущей записью. `leftover_days` (0–3, в UI «варим ещё на N дней») ставит столько `leftover` в следующие пустые слоты того же приёма в пределах недели; занятые пропускаются. |
| `DELETE /recipes/{rid}` | Удалить рецепт пространства; записи плана остаются с `recipe_id = NULL` и `title_snapshot`. Каталожный — `403`. |
| `DELETE /plan/{day}/{slot}?version=` | Очистить слот. |
| `POST /plan/{day}/{slot}/skip` `{version}` | Пропущено: `status = skipped`; связанные `leftover` становятся `cook` (как при замене, §6). |
| `POST /plan/{day}/{slot}/reopen` `{version}` | Снять «приготовлено» или «пропущено»: `status = planned`. Списание не возвращается; `leftover`, ставшие `cook`, не возвращаются. |
| `POST /plan/{day}/{slot}/move` `{to_day, to_slot, version, confirm_unsafe?}` | Перенести пропущенную запись в пустой слот этой или следующей недели: запись получает новый слот и `status = planned`. Слот занят — `409`. |
| `POST /plan/{day}/{slot}/cooked` `{writeoff: [{pantry_id, action, qty?}], version?, op_id?, confirm_unsafe?}` | Приготовлено: `status = cooked`; `action` ∈ `subtract` (по умолчанию количество из рецепта в единице «Дома»; не переводится — ставится `low`), `low`, `out`, `remove`. Запись уже `cooked` или устаревший `version` — `409`, списание не повторяется; повтор с тем же `op_id` (вид `plan.cooked`) возвращает текущую запись. `pantry_id` не из «Дома» пространства — `409 pantry_changed`, ничего не меняется; пустой `writeoff` — без списания. У `leftover` списания нет. |
| `GET /plan/{day}/{slot}/writeoff` | Список к списанию для стоящего блюда: строки «Дома» пространства, сопоставленные с ингредиентами блюда, с предложенным `subtract` и количеством в единице строки (`need_qty`/`need_unit` в масштабе порций записи; не пересчитывается — `null`). Пустой слот — `404 row_deleted`; у `leftover` и записи без рецепта список пуст. |
| `POST /plan/{day}/{slot}/alternatives` | Три замены с причинами. |
| `POST /plan/{day}/{slot}/swap` `{recipe_id, version, allow_allergen?}` | Замена в один тап на готовый вариант слота из `alternatives` записи плана: порции дня и варка впрок сохраняются, заменённое блюдо становится первым вариантом. Рецепт не из вариантов — `400`; устаревший `version`, `cooked`/`skipped`/`leftover` — `409 plan_changed`; небезопасный вариант — `409 unsafe_recipe` без `allow_allergen`. |
| `POST /plan/generate` `{week, mode: empty\|all, seed?}` | Запустить асинхронную сборку недели (§4) и ответить `202` с заданием. Одна `running`-задача на пространство+неделю: повторный `POST`, пока идёт, возвращает ту же задачу. Перед записью удаляет запланированные записи слотов, которых больше нет в пословном расписании дня (и запланированные остатки удалённого сваренного блюда); перекусы (`snack`) не создаёт и не удаляет. |
| `GET /plan/generate/{job_id}` | Состояние задачи: `status` (`running`/`done`/`error`), этап по-русски, `progress` 0..1, `agent_used`/`agent_rounds`; завершение шлёт обычный `change` плана по SSE. |
| `GET /plan/generate/current?week=` | Последняя задача недели (сначала `running`) — возобновить опрос после повторного открытия. |
| `GET /plan/comments?week=`, `POST /plan/comments`, `DELETE /plan/comments/{cid}` | Комментарии. |
| `GET /pantry`, `POST /pantry`, `PATCH /pantry/{pid}`, `POST /pantry/{pid}/adjust`, `DELETE /pantry/{pid}` | «Дома». |
| `POST /pantry/receipt/parse`, `POST /pantry/receipt/apply` | Скан QR фискального чека РФ/КЗ через публичные ОФД без токенов → превью базовых продуктов → добавление выбранных в «Дома» (FR-PANTRY-7). |
| `GET /shopping?week=` | Единый список «Купить» пространства с подсказками: `sources` (блюда выбранной недели плана с днём `day`, которым нужен продукт; `week` устарел и задаёт только неделю плана) и `have` (`have`/`low`/`none` — насколько закрывает «Дома»). План и «Дома» строки не добавляют и не убирают. |
| `POST /shopping/recipes {week?}` | «Добавить всё для рецептов»: материализует продукты записей `planned`/`cook` выбранной недели плана (по умолчанию текущей) в явные строки (`origin = recipe`) единого списка, уже имеющиеся продукты не трогает. Ответ — `{added, skipped}`. |
| `GET /shopping/export?week=` | Текст единого списка по отделам: первая строка «Купить», затем название отдела и строки «— продукт количество единица»; «по вкусу» — без количества; купленное и скрытое не выводится; `week` устарел и игнорируется. |
| `POST /shopping/share {week?}` | Тот же текст через бота всем участникам пространства, кроме автора: у каждого свой способ доставки, в начале — кто поделился. Длинные списки режутся на несколько сообщений в пределах лимитов (HTML экранирован); второй вызов раньше чем через минуту — `429 rate_limited` (строка `kind = share` в `food_rate_events`); пустой список ничего не отправляет. Ответ — `{empty, reached, unreached[], chunks}`. |
| `POST /shopping/widget {week?, audience}` | Интерактивный HTML-виджет единого списка в Telegram (`self` — только себе, `family` — всем участникам с привязкой Telegram, включая вызывающего). Строка на каждую не скрытую позицию со статусом `🟧`/`✅`; нажатие переключает «куплено» через бота, состояние уходит во все активные виджеты пространства и в поток WebApp. Ответ — `{empty, reached, unreached[], unavailable}`; `unavailable: true`, когда Telegram отклонил HTML-виджеты для бота. Пустой список ничего не отправляет. |
| `POST /shopping/live {week?, audience}` | Живое сообщение единого списка со ссылкой на «Купить» в WebApp (`/food?tab=shopping`; `self` — себе, `family` — всем участникам): у каждой позиции явный статус `🟧`/`✅`, каждый получает сообщение своим способом доставки и привязками, копии отслеживаются по платформам и правятся на месте 24 часа после изменений списка. Ответ — `{empty, reached, unreached[]}`. |
| `POST /shopping/clear {week?}` | Очищает единый список пространства: удаляет явные строки, правки и отметки покупок; план и рецепты сами строк не добавляют. Ответ — `{cleared}`. |
| `POST /shopping/manual`, `POST /shopping/manual/{mid}/adjust`, `DELETE /shopping/manual/{mid}` | Явные строки; добавление всегда видно и очищает правку продукта. |
| `PUT /shopping/{product_key}/bought` `{bought, op_id}` | Куплено или снять (`week` устарел и игнорируется). |
| `PUT /shopping/{product_key}/override` `{qty?, unit?, hidden?}` | Правка итога строки или скрытие в едином списке; явное добавление продукта очищает правку (`week` устарел). |
| `GET /prefs`, `PATCH /prefs`, `GET /prefs/me`, `PATCH /prefs/me`, `DELETE /prefs/me/notes/{nid}` | Настройки и запомненное. `meals.days` — пословное расписание (7 списков пн..вс, только `breakfast`/`lunch`/`dinner`, пустой день — выходной; `snack` в расписании недопустим). `prefs/me` и `members` отдают «не ем»/«не люблю» дважды: `never_ingredients`/`dislike_ingredients` (id для записи) и `never`/`dislike` (`{id, name, aisle}` для показа). |
| `GET /ingredients?q=&limit=` | Поиск по справочнику для выбора «не ем»/«не люблю» и форм «Дома»/«Купить»: префикс по имени и синонимам после той же нормализации (`ё` → `е`), триграммный запасной вариант с явными порогами (`similarity > 0.2`, `word_similarity > 0.35`), так что «памидор» находит помидор; только `approved`; пустой запрос — пустой список. Порядок: точное совпадение всего имени или составного синонима; затем совпадения по началу слова в имени или в синониме из одного слова по убыванию `recipe_count`; затем такие же внутри составных синонимов («молодой чеснок»); затем опечатки по похожести, где `recipe_count` решает только равенство; последним — имя. `food_ingredients.recipe_count` — число видимых главных рецептов каталога с продуктом; его пересчитывают в конце импорта и при включении или отключении источника (поиск только читает; сбой пересчёта пишется в лог и не роняет импорт). Ответ несёт `default_unit` (§2, «Единица продукта по умолчанию»; `null` — только когда о продукте ничего не известно), быструю порцию `default_qty` (пин или вывод из весов; `null` — без порции, как у специй, или когда привычную единицу не пересчитать из пина) и `suggestions` (до трёх чипов, первый — порция; без порции пусто). |
| `GET /stream?week=` | Поток событий (§6). |
| `POST /voice` | Голос (§7), ответ — поток событий. |
| `POST /voice/livekit` | LiveKit-сессия голосового листа (§7): `{screen?, week?}` → `{url, token, room, identity, expires_at}`, уникальная комната и диспатч агента; только сессия, без LiveKit настроек — `503`. |
| `GET /proposals?status=pending`, `GET /proposals/{pid}`, `GET /proposals/{pid}/a2ui`, `POST /proposals/{pid}/apply`, `POST /proposals/{pid}/reject` | Предложения: список/одно, A2UI-поверхность карточки (v1.0, food-каталог) и apply/reject. |
| `POST /proposals/{pid}/apply-personal`, `POST /proposals/{pid}/drop-personal` | Личная часть (заметки, оценки) — только автор (§7). |
| `POST /proposals/{pid}/undo` | Вернуть применённое (§7). |

## 11. Альтернативы

| Решение | Выбрано | Отвергнуто и почему |
|---|---|---|
| Новый мини-апп | Отдельное приложение `food` пространства | Расширить «Склад»: другие данные, другие участники (семья, а не мастерская), смешались бы права и онбординг. |
| Поиск | PostgreSQL: `tsvector` + `pg_trgm` + поиск по `ingredient_id` | Meilisearch или OpenSearch: ещё один сервис и синхронизация индекса. Если бенчмарк F3-1 не уложится в 200 мс — сначала таблица заранее посчитанных лучших рецептов, внешний движок — последним. |
| Где хранить каталог | Те же таблицы с `workspace_id IS NULL`, как у «Склада» | Отдельная схема или база: проще исключить из бэкапа, но ссылки из планов на рецепты пересекли бы границу, а рецепты пространств пришлось бы держать отдельно. |
| Обновления у второго участника | SSE со снимком первым сообщением, LISTEN/NOTIFY между репликами | Опрос раз в 2 с: задержка до 2 с и постоянные запросы. Журнал событий с `Last-Event-ID`: таблица, очистка и логика догрузки; снимок закрывает рассинхрон без журнала. Хаб в памяти одной реплики: не работает при двух репликах. WebSocket: двусторонний канал не нужен. |
| Подбор недели | Детерминированный подборщик на сервере | LLM для всей недели: дольше 10 с, дороже, непредсказуемо, ограничения (аллергены, время) не проверить. |
| Изменения от агента | Только предложения, подтверждает человек | Прямые изменения (`food:write`): ошибка распознавания или prompt injection меняют план без ведома людей. |
| Контекст для агента в голосе | Снимок контекста в запросе (одноразовый `POST /voice`); в LiveKit-диалоге — история реплик в памяти сервиса и чтение инструментами `food_*` по требованию | Hermes читает MCP своим токеном: нужен токен на каждого говорящего. |
| Каталог | Локальная копия текста | Ссылки на сайты с поиском по их API: у сайтов нет открытого API, без локальной копии нельзя искать по продуктам, считать клетчатку и масштабировать порции. |
| Разметка шагов | В фоне при постановке в план | При открытии: ожидание LLM на главном экране. Сразу для всего каталога: сотни тысяч вызовов ради рецептов, которые никто не откроет. |
| «Купить» | Явные строки + подсказки при чтении (§5) | Автоматически склеивать план и ручные строки: команды человека перекрываются планом и «Дома», добавленное пропадает. Строки плана появляются только по кнопке «Добавить всё для рецептов». |
| Блокировка импорта | Advisory lock на удерживаемом соединении | Аренда строки (`SKIP LOCKED`, как у напоминаний): для многосуточного процесса нужно продлевать аренду; блокировка сессии снимается сама при падении. |
| «Шеф» | На устройстве (после F0-1) | Web Speech API: в WebView Telegram недоступен или шлёт звук сторонним сервисам. Поток на сервер: микрофон всё время передаёт звук наружу. |

## 12. Риски и безопасность

| Риск | Чем грозит | Что делаем |
|---|---|---|
| Пропуск аллергена | Блюдо с аллергеном в плане | Одна проверка для всех путей (§4): закрытый список, второй барьер по тексту, любой неопознанный или черновой ингредиент — небезопасно; агент обойти не может; тестовые векторы. |
| Строгое правило аллергенов оставит мало рецептов | Семье с аллергией почти нечего предложить | Доля `all_matched` среди 10 тыс. лучших проверяется отчётом F2-9 (сначала на povarenok). Условие выпуска — ≥ 60 %; ниже — до выпуска расширяется справочник (частые неопознанные строки, базовые продукты вроде соли и перца), а не ослабляется правило. |
| Prompt injection из текста рецепта или речи | Агент предлагает лишние изменения, в рецепте появляется чужой текст | Только предложения, проверка операций, экран «было → стало» со всеми операциями и заметками, у агентов нет прямой записи; проверка разметки шагов и вывод только текстом. |
| Запрос на внутренний адрес через импорт по ссылке (SSRF; после выпуска) | Доступ к сервисам кластера | Проверка публичного адреса на каждом редиректе, лимиты размера и времени (§3). |
| Утечка токена агента | Чужие предложения в пространстве | Токен даёт только чтение и предложения; применить может только человек; токен отзывается в профиле. |
| Данные семьи у облачного LLM | Аллергии и комментарии у третьей стороны | Адреса выбирает владелец; в журнал текст не пишется; раздел «Приватность» в USER_GUIDE. |
| STT или LLM недоступны | Голос не работает | Остальной модуль работает, событие `error`, «Повторить» (NFR-REL-4). |
| Права на контент | Требование удалить данные | Решение N-1 (13.12.2026): сайты не обходятся, каталог — только датасеты Hugging Face (povarenok), у них своя лицензия не даёт прав на рецепты; только внутри сервиса, ссылка на оригинал, `food source disable <code>` скрывает источник одной командой, реальные страницы сайтов в репозиторий не кладутся. |
| Сайт поменял разметку или блокирует (после выпуска, обход сайтов) | Импорт ломается | Остановка при 403 и при > 20 ошибках из 100, `food import status`. |
| Ложные дубли | Разные блюда склеились | Ключ включает состав; выборочная проверка N-4; оценки привязаны к рецепту, а не к группе. |
| Потерянное уведомление или обрыв потока | У второго участника устаревшие данные | Снимок при каждом подключении; закрытие потока при сомнении; изменения перечитывают строку. |
| Размер базы (оценочно 1–2 ГБ) | Долгий бэкап | Всё в бэкапе; если станет мешать — отдельный дамп таблиц каталога с другим расписанием. |
| Стоимость LLM | Счёт за вызовы | Разметка в фоне с дневным лимитом и single-flight, лимит голосовых запросов. |
| Фото — оригиналы через `imageproxy` (до 8 МБ, 6 параллельно) | Медленная лента на мобильной сети | `Cache-Control` на клиенте; превью — отдельная работа после выпуска. |
| `sqlc` не знает `pg_trgm` (`similarity`, `gin_trgm_ops`) | Генерация запросов падает в первой стори | Проверено в F1-1: `sqlc` разбирает `%` и `similarity` без заглушек (`queries/food_catalog.sql`). Индексные выражения с `craft_search_text` внутри своих функций требуют `SET search_path` у функции: сборка индекса идёт с урезанным `search_path`. |
| Микрофон и удержание экрана в WebView Telegram | «Шеф» и «экран не гаснет» не работают | F0-1 до основной разработки; без Wake Lock — баннер. |

## 13. WebApp

- Фича `web/src/features/food`, ленивый чанк, регистрация в
  `web/src/features/registry.ts`. Вкладки: «Неделя», «Рецепты», «Продукты».
  Карточка рецепта и готовка — вложенные экраны. Макет — [`mockup.html`](mockup.html).
- Данные — react-query, мутации оптимистичные, обновление кэша по потоку
  (§6).
- Офлайн: очередь операций с `op_id` в IndexedDB (`idb`); рецепт для готовки —
  в IndexedDB; фото — HTTP-кеш браузера (`docs/WEBAPP.md`, раздел «PWA и
  кеш»). Service worker убран: он переполнял хранилище.
- Компоненты `cv-*` и Base UI, без новых UI-библиотек. Бюджет чанка ≤ 60 КБ
  gzip проверяет `size-limit` в `make check`.
- **Удержание экрана** в режиме готовки: Screen Wake Lock API, повторный
  запрос при `visibilitychange`. Нет API или отказ — баннер «экран может
  погаснуть».

### Быстрый рецепт

Блюдо, которое семья готовит по памяти, не требует полного рецепта: голосом,
в чате ассистента или через MCP (`food_recipe_quick`) называется блюдо и его
ингредиенты, сервер создаёт обычный рецепт пространства без шагов
(`CreateOwnRecipe`), а при `day` + `slot` сразу ставит его в слот плана
(`SetPlanSlot`, можно с `leftover_days`). Инструмент пишет без карточки
подтверждения, как и ручное создание: занятый слот, небезопасное блюдо или
неверный слот оставляют рецепт созданным и возвращают `place_error`. Шаги, фото
и время дописываются позже в редакторе рецепта, отдельного вида «черновик» нет.

Полный рецепт из чата или MCP пишет `food_recipe_save`: без `recipe_id` это
`CreateOwnRecipe`, с ним — `UpdateOwnRecipe` (меняются только присланные поля,
список заменяется целиком, рецепты каталога не меняются). Инструмент тоже пишет
без карточки подтверждения и возвращает строки ингредиентов, не найденные в
справочнике. Голосовому ассистенту он не выдаётся.

### Таймеры

Таймер живёт на сервере (`food_timers`), поэтому уход со страницы его не
теряет, а второй участник видит тот же. Кнопка в режиме готовки запускает его
сразу на экране и сохраняет на сервере; без сети он остаётся локальным.
Запущенные таймеры видны и на остальных вкладках «Покушать».

Сразу после запуска поставившему приходит сообщение в мессенджер с временем
начала и окончания (в поясе пространства): по нему видно, когда таймер
запущен, даже если сигнал пропущен. В этом сообщении есть кнопка «Остановить», в
сообщении о сработавшем таймере — «Отключить». Где бы таймер ни остановили (чат,
приложение, колонка), оба сообщения переписываются на «остановлен» и теряют
кнопку.

Сработавший таймер остаётся в «Покушать» и в режиме готовки, пока его не
отключат. Отключение убирает уведомление с телефона и глушит колонку. Завершённый
таймер Home Assistant отменить не даёт и колонке ничего не сообщает, поэтому
сервер останавливает её медиаплеер (`HOMEASSISTANT_TIMER_PLAYER`); прошивка
колонки должна по этой команде прекращать звонок.

Планировщик (`food.timers`) раз в 2 секунды одним `UPDATE … RETURNING`
забирает сработавшие, так что две реплики не позвонят дважды. Поставивший
получает сообщение в мессенджер и, если настроено, сигнал через Home
Assistant: на свой телефон (Android — поток будильника и озвучка, iPhone —
критическое уведомление) и объявление на выбранных голосовых колонках
(`assist_satellite.announce`). Опоздавший больше чем на час (простой сервера)
не звонит. Автоматизации в Home Assistant не нужны: сервер вызывает сервисы
сам. Instance Home Assistant принадлежит одной семье, поэтому доступен только
пространству из `HOMEASSISTANT_SPACE_ID`.

Колонка со своим таймером (`HOMEASSISTANT_TIMER_LIST`) ведёт отсчёт сама:
каждый таймер приложения создаётся в её списке таймеров Home Assistant
(`timer_list.create_timer`) с тем же названием и удаляется при остановке.
Таймер, отменённый на колонке (голосом или в Home Assistant), сервер замечает
раз в несколько секунд по статусу `cancelled` и останавливает у себя. Пропавший
из списка таймер не трогается: перезапуск Home Assistant не должен отменять
сигнал на телефон. Голосом и по MCP:
`food_timer_start`, `food_timer_list`, `food_timer_cancel`.

### Рецепт по ссылке

«Новый рецепт → Из ссылки» (и инструмент MCP `food_import_url`) запускает
задание импорта (`food_recipe_imports`): личный рецепт пространства
(`source = manual`, имя источника «Свой рецепт», `source_url` сохранён)
появляется в «Рецептах» сразу с меткой «Импорт…», а шаги
«Загрузили страницу → Нашли рецепт → Достали фото → Привязали ингредиенты»
идут в фоне и переживают закрытие экрана и рестарт сервера.

- Загрузка — обычный HTTP с теми же SSRF-защитами, что у прокси картинок
  (только публичные адреса на веб-портах, лимиты размера/времени/редиректов,
  только http/https без userinfo); сайт, закрытый от роботов, открывается
  заново через Camofox REST, когда задан (`FOOD_IMPORT_BROWSER_URL/_KEY`),
  иначе шаг честно падает с подсказкой вставить текст вручную.
- Разбор — сначала разметка schema.org/Recipe (JSON-LD, затем microdata:
  название, описание, порции, времена, строки ингредиентов, шаги с
  `HowToStep`/`HowToSection`, фото, питание при наличии); без разметки
  очищенный текст страницы уходит агенту с одним обязательным инструментом
  `food_recipe_draft` (строгая схема, проверка в Go, ничего не выдумывается:
  нет количества — пустое поле). Текст системного сообщения — скилл
  `docs/hermes-skills/recipe-extract/SKILL.md`.
- Фото скачиваются, ужимаются (stdlib: ≤1280 px, JPEG ≤300 КБ) и хранятся у
  нас (`food_recipe_photos`), а не по внешней ссылке.
- Ингредиенты привязываются к справочнику тем же нормализатором, что у
  ручной формы; готовый черновик ждёт экрана проверки (та же форма, метка
  «Ждёт проверки»), сохранение формы — обычный рецепт и метка гаснет;
  при неудаче метка «Не удалось» с шагом, на котором импорт остановился.

### Поиск

- `q` нормализуется так же, как `craft_search_text` («ё» → «е»), слова
  сопоставляются: с `search` (`websearch_to_tsquery('russian')`) и с
  продуктами справочника (синонимы, затем `pg_trgm` ≥ 0,5) через
  `food_recipe_ingredients`.
- Без `q` порядок — `(rating_bayes, views, id)` по убыванию; с `q` — `(score, views, id)`, где
  `score = ts_rank × 2 + доля найденных продуктов + rating_bayes / 5`; доля —
  сколько слов запроса, распознанных как продукты, есть в рецепте, к числу
  таких слов.
  Курсор — последняя тройка.
- Доля «есть дома» считается для возвращённой страницы.
- Рецепты с продуктом из «не ем» любого участника в поиске не показываются
  (как небезопасные), по id открываются с пометкой.

### Единицы и округление

Одинаковые правила в Go (`units/`) и TypeScript; общий файл векторов
`internal/features/food/units/testdata/vectors.json` проверяется в обоих.

- Граммы и миллилитры, до ближайшего, половина — вверх: < 20 — до целого (не
  меньше 1 г: 7 г желатина не превращаются в 5 г); 20–50 — шаг 5; ≥ 50 — шаг 10; если после округления ≥ 1 000 — кг или л с
  одним знаком, «,0» не пишется («1 кг», «1,2 кг»).
- Штучные единицы (шт, ложки, зубчики, стаканы, щепотки) — до ближайшей ½
  («2½ ст. л.»), не меньше ½.
- Таймер без разметки: клиент ищет в тексте шага «N мин(ут)», «N–M минут»
  (берётся M), «полчаса», «N ч(аса)»; найденное время становится кнопкой
  таймера. Таймер хранит время окончания и сверяется с часами.
- Падежи — три формы из словаря; дробные значения берут форму родительного
  падежа единственного числа («1½ зубчика», «2,5 стакана»).
- Для показа главнее `qty`/`unit`, для сложения — `grams`.
- Диапазон `qty`–`qty_max` масштабируется с обеих сторон.
- Карточка без явного числа порций открывается на порциях пространства, а
  выпечка и десерты (`bake`, `dessert`) — на порциях самого рецепта: торт
  пекут целиком.
- Числа внутри исходного текста шага не пересчитываются; если порции не равны
  базовым, рядом с шагом виден множитель «×1,5» (принятое ограничение,
  FR-REC-1).

## 14. Объём и производительность

- **Объём:** около 154 тыс. исходных рецептов (154 158 povarenok), по 7–10 КБ с ингредиентами, шагами и индексами — 1–1,6 ГБ. Индексы GIN и триграмм могут оказаться
  больше оценки — проверяется на пробном импорте F0-2.
- **Поиск** ≤ 200 мс p95 — цель, проверяется бенчмарком в F3-1 на 300 тыс.
  записей; запасной путь — §11.
- **Подбор** ≤ 1 с p95: SQL-предфильтр и 2 000 кандидатов в памяти.
- **Первый импорт:** povarenok (154 тыс.) — меньше 30 минут (F2-1), eda (2,3 тыс., после выпуска) —
  секунды. Обход сайтов (после выпуска) при паузе 2,5 с, параллельно по
  источникам: food.ru (167 тыс.) около 5 суток, eda.ru (58 тыс.) около 2 суток.
- **Соединения на реплику:** пул `pgxpool` + 1 слушатель + 1 на каждый
  идущий импорт или задачу под блокировкой + 1 на каждый идущий голосовой
  запрос (на время до 35 с; при 2–4 участниках — не больше 4). Размер пула
  и `max_connections` должны это вмещать (`docs/DEPLOY.md`).
- **Поток:** одно изменение — 2–4 чтения строки.
- **LLM-разметка** — не больше `FOOD_ENRICH_DAILY_LIMIT` рецептов в сутки.

### Ключевые проверки

Тесты пишутся в стори; сквозные, которые нельзя потерять:

- аллергены: векторы `nutrition/testdata/allergens.json`, неопознанный и
  черновой ингредиент, все пути в план;
- единицы: общие векторы Go и TypeScript;
- `shopping.Build`: табличные тесты, включая покупки и «Дома» из покупок;
- поток: изменение между подпиской и снимком не теряется; две реплики
  (интеграционный тест с testcontainers);
- предложения: двойное применение, `plan_changed`, повторная проверка.

## 15. Открытые вопросы и результаты прототипов

- **F0-1 (микрофон, удержание экрана, распознавание в WebView):** таблица
  «платформа × wake lock × микрофон × распознавание × задержка × размер» и
  выбор технологии для «Шефа» — сюда. Там же: звук и вибрация таймера при
  открытом и свёрнутом приложении (FR-COOK-5, FR-COOK-11). Пока не заполнено.
  Инструкция — [`checks/F0-1.md`](checks/F0-1.md); код страницы — `web/src/lab`
  (временный, dev-only).

  | Платформа | Wake lock | Микрофон | Распознавание | Задержка | Размер | Звук таймера | Вибрация |
  |---|---|---|---|---|---|---|---|
  | Telegram Android | | | | | | | |
  | Telegram iOS | | | | | | | |
  | Element Android | | | | | | | |
  | Element iOS | | | | | | | |
  | Chrome Android | | | | | | | |
  | Safari iOS | | | | | | | |

  Решение по критериям §7 («Шеф» или кнопка микрофона; где нужны баннер и
  запасной сигнал): _не принято_.
- **F0-2 (пробный импорт):** доли заполненности, доля неопознанных
  ингредиентов, маппинг полей povarenok; доля `all_matched` (условие выпуска ≥ 60 % среди 10 тыс. лучших) — по отчёту F2-9 (§12),
  размер индексов — в [`SOURCES.md`](SOURCES.md).
  Итог пробного импорта 1000 лучших по лайкам рецептов (подробно — в
  [`SOURCES.md`](SOURCES.md), «Пробный импорт povarenok»):
  - лайки есть у 16 % рецептов (25 114 из 154 158), остальным `likes = NULL`
    и ранг строится по `views`;
  - названия ингредиентов — закрытый словарь сайта: 1108 различных названий
    на 1,38 млн строк, 500 названий покрывают 98,8 %; количество — отдельное
    свободное поле (нет у 17 % строк), единицы сокращены («ст. л.», «зуб.»),
    встречаются сущности HTML, юникодные дроби, диапазоны «2..3», названия
    вместо единиц; `units` и разбор §3 должны это пережить;
  - в выборке время указано у 53 %, порции у 40,5 %, шаги у 96,7 %; КБЖУ «на
    порцию» есть только там, где есть порции, и в 3 % случаев нелепое
    (более 2000 ккал) — нужна проверка;
  - фото шагов не совпадают с шагами по числу (импорт хранит их только при
    совпадении один в один — фото получают ~40 % рецептов с шагами), кухни в данных нет.
  Доля неопознанных ингредиентов после N-9 и `all_matched` — по F2-9.
- **F2-9 (приёмка каталога), первый прогон 2026-12-13:** 119 519 рецептов
  povarenok за 3 мин 50 с; `all_matched` среди 10 тыс. лучших главных версий —
  99,9 % (условие выпуска ≥ 60 % выполнено заранее); строк сопоставлено 100,0 %,
  с граммами — 99,4 %; групп дублей 372. Дополнение N-9 не требуется.
  Подробно — в [`checks/F2-9-acceptance.md`](checks/F2-9-acceptance.md).
- **N-1 (права на контент) — решено 13.12.2026:** ни один сайт не обходится, в
  первом выпуске каталог — только датасеты Hugging Face (povarenok),
  страницы сайтов в `testdata` не хранятся; обход и импорт по ссылке — после
  выпуска (§3, §12; SOURCES.md).
