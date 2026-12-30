# База данных

PostgreSQL 17 — единственное хранилище состояния. Доступ к ней идёт только
через `internal/store`: пул `pgx/v5`, запросы из `sqlc`, схема из миграций
`goose`, встроенных в бинарник.

## Миграции

- Файлы: `internal/store/migrations/NNNNN_<тема>.sql`, встроены через `embed`.
- Нумерация сквозная и **не переиспользуется**. Применённую миграцию править
  нельзя: изменение схемы — это новая миграция.
- В каждой миграции есть `-- +goose Up` и `-- +goose Down`. Down нужен для
  локальных экспериментов, в продакшене откат — отдельное осознанное решение.
- `serve` применяет миграции при старте; вручную:

```text
cublyverse migrate up
cublyverse migrate status
```

Отдельной команды «проверить миграции» в `make check` нет, но интеграционные
тесты поднимают `postgres:17` через testcontainers и применяют миграции с нуля
— это и есть проверка «миграции накатываются на чистую БД». Без Docker эти
тесты пропускаются, и такая проверка не выполняется.

### Список миграций

| Версия | Файл | Что создаёт |
|---|---|---|
| 00001 | `00001_init.sql` | `users` — SSO-пользователи и `PrincipalID`. |
| 00002 | `00002_messenger_bindings.sql` | `messenger_bindings` — проверенные привязки Telegram/Matrix. |
| 00003 | `00003_interactions.sql` | `interactions` — реестр действий и выборов бота. |
| 00004 | `00004_sessions.sql` | `sessions` — Bearer- и cookie-сессии. |
| 00005 | `00005_auth_pending.sql` | `auth_pending` — незавершённые входы и подтверждение привязки. |
| 00006 | `00006_interaction_principal_payload.sql` | `principal_id` и `payload` у `interactions`. |
| 00007 | `00007_reminders.sql` | `reminders` и `reminder_occurrences`, индексы и `CHECK`-и. |
| 00008 | `00008_api_tokens.sql` | `api_tokens` — персональные токены. |
| 00009 | `00009_legacy_reminders_import.sql` | `legacy_reminders_import` — комната ожидания импорта n8n. |
| 00010 | `00010_workspaces.sql` | `workspaces`, `workspace_members` — общие пространства без ролей: участник имеет полный доступ. |
| 00011 | `00011_craft.sql` | «Бусинки»: `craft_manufacturers`, `craft_categories` (13 типов материалов), `craft_catalog_items` (глобальные и частные позиции каталога), `craft_inventory` и `craft_inventory_log` (остатки workspace и их история), `craft_projects`, `craft_project_materials`, `craft_wishlist_items`, `craft_wishlist_links`. |
| 00012 | `00012_oauth.sql` | `oauth_clients`, `oauth_codes`, `oauth_tokens` — собственный OAuth 2.1 сервер для MCP: клиенты (DCR и CIMD), одноразовые коды с PKCE, пары access/refresh с ротацией. |
| 00013 | `00013_catalog_sync.sql` | `craft_catalog_sync_runs` — журнал запусков скраперов глобального каталога: источник, статус `running`/`ok`/`failed`, счётчики `created`/`updated`/`unchanged`, текст ошибки. |
| 00014 | `00014_reminders_recurrence.sql` | Гибкое повторение напоминаний: `interval_count`, `month_week_position`, `month_weekday`, `start_date`, `end_kind`, `end_date`, `end_count`, `occurrences_fired`, `finished_at`; новые `CHECK` и бэкфилл старых строк под прежнее поведение. |
| 00015 | `00015_spaces.sql` | Пространства по мини-аппам (`workspaces.app`, `personal`); напоминания получают `workspace_id` (существующие переезжают в личное пространство автора) и получателей `reminder_recipients`; у OAuth убрана привязка к пространству, гранты удалённых адресов `/mcp/w/…` удаляются. |
| 00016 | `00016_craft_reference.sql` | Настраиваемый склад: `craft_categories` и `craft_manufacturers` получают `workspace_id` (строки без него — эталон официальных каталогов), у категорий — свои поля `fields` и связь `catalog_slug`; новые `craft_units` и `craft_space_catalogs`. Существующие склады получают копии категорий, все единицы и оба каталога. |
| 00017 | `00017_craft_stock_attrs.sql` | `craft_inventory.attrs`: значения, бывшие у позиции до связи с официальной (`legacy`), и цвет склада на случай, когда в каталоге его нет. |
| 00018 | `00018_photo_colors.sql` | `craft_catalog_items.photo_color_hex`, `photo_color_url`, `photo_color_at`: приблизительный цвет из фото товара, отдельно от опубликованного. |
| 00019 | `00019_shop_colors_and_keys.sql` | `craft_catalog_items.shop_color_hex` — цвет из таблицы магазина; `app_keys` — секреты, которые сервер создаёт сам (ключ подписи прокси картинок). |
| 00020 | `00020_search_text.sql` | функция `craft_search_text`: нижний регистр без латинской диакритики, «ё» как «е»; поиск склада сравнивает тексты в этом виде. |
| 00021 | `00021_beads_in_grams.sql` | бисер, стеклярус и рубка в граммах: то, что считалось в упаковках, пересчитано по 5 г (остатки с пометкой и записью в журнале, планы проектов, закупки, единица позиций и категорий). |
| 00022 | `00022_drop_user_timezone.sql` | у пользователя больше нет часового пояса: колонка `users.timezone` удалена. Пояс хранит каждое напоминание; WebApp берёт его из браузера при каждом сохранении. |
| 00023 | `00023_user_delivery_mode.sql` | `users.delivery_mode`: куда пользователь получает напоминания (`telegram`, `matrix`, `telegram_then_matrix` по умолчанию, `all`). |

| 00024 | `00024_food_app.sql` | «Покушать»: `workspaces_app_check` пересоздан и допускает `app = 'food'`. Down удаляет пространства `food` и возвращает прежнее ограничение (только для разработки). |
| 00025 | `00025_food_catalog.sql` | «Покушать», каталог (DESIGN §2): расширение `pg_trgm` (первая миграция с `CREATE EXTENSION`; Down его удаляет), функция `food_synonyms_text`, справочники `food_sources`, `food_aisles`, `food_equipment`, `food_cuisines`, `food_known_dishes`, ингредиенты `food_ingredients` и `food_ingredient_unmatched`, рецепты `food_recipes` (общий каталог — `workspace_id IS NULL`; `search tsvector` генерируется из названия и описания) с `food_recipe_ingredients`, `food_recipe_steps`, `food_recipe_equipment`, журнал `food_import_runs`. Индексы: GIN по `search` и `allergens`, `pg_trgm` по названию рецепта, имени и синонимам ингредиента, частичный по рейтингу каталога. |
| 00026 | `00026_food_space.sql` | «Покушать», данные пространства (DESIGN §2): `food_prefs`, `food_member_prefs`, `food_recipe_feedback`, `food_favorites`, `food_plan_entries` (уникально `(workspace_id, day, slot)`, `recipe_id` обнуляется при удалении рецепта, запись живёт на `title_snapshot`), `food_plan_comments`, `food_pantry_items`, `food_purchases`, `food_shopping_manual`, `food_shopping_overrides`, `food_applied_ops`, `food_rate_events`. Всё пространственное каскадно удаляется с `workspaces`; личное (`food_member_prefs`, `food_recipe_feedback`, `food_rate_events`) — с пользователем, авторство общих строк — `SET NULL`. `week` обязан быть понедельником. Отсутствующая строка настроек читается как значения по умолчанию (`food.Service.Prefs`, `MemberPrefs`). |
| 00027 | `00027_food_protein_kinds.sql` | «Покушать»: в `protein_kind` ингредиентов и рецептов добавлены `turkey`, `duck`, `goose`, `rabbit`, `game` (раньше птица шла как `chicken`, кролик и дичь — как `none`). Down возвращает старые значения. |
| 00028 | `00028_food_snack_dish_type.sql` | «Покушать»: в `dish_type` рецептов добавлено `snack` (закуски и бутерброды; раньше — `other`). Down возвращает такие рецепты в `other`. |
| 00029 | `00029_food_import.sql` | «Покушать», импорт povarenok (F2-1): `food_recipes.source_rubrics text[]` (цепочка рубрик источника для этапов признаков), `likes` и `servings` допускают `NULL` («источник не сказал»; читатель подставляет своё значение), без значений по умолчанию. Down возвращает `likes = 0`, `servings = 1` и ограничения `NOT NULL`. |
| 00030 | `00030_food_ingredient_unit_grams.sql` | «Покушать», граммы строк рецептов (F2-4): `food_ingredients.unit_grams jsonb NOT NULL DEFAULT '{}'` — вес одной единицы без собственного веса (`{"can": 185}`), переопределяет типичный вес единицы. Down удаляет колонку. |
| 00031 | `00031_food_nutrition_computed.sql` | «Покушать», признаки рецепта (F2-5): `food_recipes.nutrition_computed boolean` — КБЖУ посчитаны этапом `features` по ингредиентам, а не взяты у источника (пересчёт заменяет только их). Down стирает посчитанные КБЖУ и столбец. |
| 00032 | `00032_food_search.sql` | «Покушать», поиск (F3-1): GIN по `labels`, индексы кухни, типа блюда и времени, частичный по рейтингу для сопоставленных рецептов (семья с аллергией). Down удаляет индексы. |
| 00033 | `00033_food_rating_views.sql` | «Покушать»: при равном рейтинге выше рецепт с большим числом просмотров (DESIGN §3) — частичные индексы порядка каталога `(rating_bayes, views, id)` вместо `(rating_bayes, id)`. Down возвращает прежние индексы. |
| 00034 | `00034_food_notifications.sql` | «Покушать», уведомления (F12-1, DESIGN §8): `food_notifications_sent` (`workspace_id`, `user_id`, `kind` ∈ `weekly`/`morning`, `for_date` — местная дата; PK все четыре) — задача раз в 5 минут под advisory lock отправляет не больше одного уведомления на дату. Личные строки уходят с пользователем, общие — с пространством. |
| 00035 | `00035_food_presence.sql` | «Покушать», живой поток (F7-1, DESIGN §6): `food_presence` (`workspace_id`, `user_id`, heartbeat открытого потока `last_seen`; PK оба) — «в модуле» значит `last_seen` не старше TTL (75 с). Личные строки уходят с пользователем, всё — с пространством. |
| 00036 | `00036_food_proposals.sql` | «Покушать», предложения (F9-2, DESIGN §7): `food_proposals` (`workspace_id`, `user_id` автора, `source` ∈ `voice`/`mcp`, `screen`, `transcript`, `explanation`, `ops`/`memories` jsonb, `status` ∈ `pending`/`applied`/`rejected`/`expired`, `personal_status` ∈ `none`/`pending`/`applied`/`dropped`, `error`, `apply_until` 48 ч, `purge_at` 30 дней). Личное уходит с пользователем, всё — с пространством. |
| 00037 | `00037_food_resolve_runs.sql` | «Покушать», суточный бюджет разбора справочника LLM (F2-10, DESIGN §3): `food_resolve_runs` (`day`, `names`) — сколько неопознанных названий ушло модели за день; задача и команда вместе — не больше 200 в сутки. Down удаляет таблицу.
| 00038 | `00038_food_share_suggest.sql` | «Покушать», реворк WebApp: `food_rate_events.kind` принимает и `share` (минутный предел повторного тапа «Поделиться списком»); `food_ingredients` получает `suggest_qty`/`suggest_unit` (`NULL` — без пина) — предвыбранная быстрая порция форм «Дома» и «Купить». Down возвращает проверку и удаляет колонки. |
| 00039 | `00039_food_breakfast_max_min.sql` | «Покушать»: отдельный лимит времени завтрака `food_prefs.breakfast_max_min integer NOT NULL DEFAULT 20` (проверка `> 0`); будний/выходной лимиты завтрака не касаются. Down удаляет колонку. |
| 00040 | `00040_food_agent_planner.sql` | «Покушать»: `food_prefs.agent_planner boolean NOT NULL DEFAULT false` («ИИ-планировщик», DESIGN §4) и таблица `food_generation_jobs` (асинхронная генерация недели с прогрессом: `id`, `workspace_id`, `user_id`, `week`, `mode`, `status`, `stage`, `progress`, `error`, `agent_used`, `agent_rounds`, `created_at`, `updated_at`; частичный уникальный индекс — одна `running` на пространство+неделю). Down удаляет таблицу и колонку. |
| 00041 | `00041_food_meals_by_day.sql` | «Покушать»: `food_prefs.meals` переходит с `{weekday, weekend}` на пословное расписание `{days: [[...]×7]}` (понедельник..воскресенье, только `breakfast`/`lunch`/`dinner`; `snack` из расписания убирается — перекус ставится по запросу). Пн–пт берут старый `weekday`, сб–вс — старый `weekend`; отсутствующий `weekday` — завтрак/обед/ужин, отсутствующий `weekend` — пусто; значение по умолчанию колонки тоже новое. Down собирает `weekday` из понедельника, `weekend` — из субботы. |
| 00042 | `00042_food_extra_image_urls.sql` | «Покушать»: `food_recipes.extra_image_urls text[] NOT NULL DEFAULT '{}'` — дополнительные фото статьи вне шагов (фото отброшенного шага-прощания и хвостовые фото датасета, DESIGN §3); свои рецепты получают пустой список. Down удаляет колонку. |
| 00043 | `00043_food_fiber_goal.sql` | «Покушать»: `food_prefs.fiber_goal_g integer NULL` (проверка `> 0` или `NULL`) — суточная цель по клетчатке для скоринга подборщика (DESIGN §4); `NULL` — цели нет. Down удаляет колонку. |
| 00044 | `00044_food_url_import.sql` | «Покушать», рецепт по ссылке: `food_recipe_imports` (задание импорта: `workspace_id`, `user_id`, `url`, `state` ∈ `pending`/`running`/`awaiting_review`/`failed`/`done`, `step` ∈ `fetch`/`parse`/`photos`/`match`/`review`, `error`, `recipe_id`) и `food_recipe_photos` (скачанные фото своих рецептов в базе: `workspace_id`, `recipe_id`, `kind` ∈ `main`/`step`, `step_pos` (`-1` для главного), `data bytea` — JPEG ≤1280 px и ≤300 КБ; уникальный `(recipe_id, kind, step_pos)`). Down удаляет обе таблицы. |
| 00045 | `00045_food_photo_object_key.sql` | «Покушать», фото импортированных рецептов в S3: `food_recipe_photos.object_key` (ключ объекта в бакете), `data` теперь допускает `NULL` (CHECK: есть либо байты, либо ключ). Старые строки с байтами переносятся в бакет при старте. Down удаляет строки без байтов и возвращает `NOT NULL`. |
| 00046 | `00046_food_planner_instructions.sql` | «Покушать»: `food_prefs.planner_instructions text NOT NULL DEFAULT ''` — пожелания семьи для ИИ-планировщика свободным текстом |
| 00047 | `00047_food_plan_alternatives.sql` | «Покушать»: `food_plan_entries.alternatives jsonb NOT NULL DEFAULT '[]'` — до двух готовых запасных рецептов слота (id рецептов массивом), замена в один тап (§4) |
| 00048 | `00048_food_shopping_recipe_origin.sql` | «Покушать»: `food_shopping_manual.origin` допускает `recipe` — строки, которые кнопка «Добавить всё для рецептов» материализует из плана (§5). Down переводит такие строки в `agent` и возвращает прежний CHECK. |
| 00049 | `00049_food_shopping_widgets.sql` | «Покушать», Telegram-виджет «Купить» (§5): `food_shopping_widgets` — по строке на отправленное сообщение с виджетом (`workspace_id`, `user_id`, `week` с CHECK на понедельник, `platform`, `conversation_id`, `remote_message_id`, `created_at`/`updated_at`; уникальный `(platform, conversation_id, remote_message_id)`, индекс `(workspace_id, week)`). По ней запрос из виджета находит пространство, неделю и получателя. Down удаляет таблицу. |
| 00050 | `00050_food_shopping_live_messages.sql` | «Покушать», живое сообщение «Купить» в Telegram и Matrix (§5): `food_shopping_live_messages` — по строке на отправленную копию (`workspace_id`, `user_id`, `week` с CHECK на понедельник, `platform`, `conversation_id`, `remote_message_id`, `created_at`/`updated_at`; уникальный `(platform, conversation_id, remote_message_id)`, индекс `(workspace_id, created_at)`). Текст не хранится: синхронизация пересобирает его из списка и правит сообщения 24 часа после отправки. Down удаляет таблицу. |
| 00051 | `00051_food_single_shopping_list.sql` | «Покушать», единый список «Купить» на пространство (§5): из `food_shopping_manual`, `food_shopping_overrides`, `food_purchases`, `food_shopping_widgets` и `food_shopping_live_messages` удаляется `week` (вместе с CHECK по понедельнику и индексом). Строки всех недель сохраняются: явные строки суммируются по продукту при чтении, из правок остаётся последняя по `updated_at`, из покупок — последняя по `bought_at` (ссылки `food_pantry_items.purchase_id` переносятся на неё), PK/уникальные ключи становятся `(workspace_id[, product_key])`. Down возвращает `week` из `created_at`/`updated_at`/`bought_at` (понедельник) и прежние ключи. |
| 00052 | `00052_food_import_failures.sql` | «Покушать», причина неудачного импорта по ссылке: в `food_recipe_imports` добавлены `fail_detail` (техническая причина), `page_bytes`, `had_markup` (была ли разметка schema.org/Recipe), `analysis` (разбор от агента, до 2000 символов) и `analyzed_at`. Текст для пользователя остаётся в `error`. Down удаляет колонки. |
| 00053 | `00053_food_dinner_to_lunch.sql` | «Покушать», «ужин доедаем на обед»: `food_prefs.dinner_to_lunch boolean NOT NULL DEFAULT false`. Включённый признак оставляет порцию приготовленного ужина на обед следующего дня той же недели при сборке недели и при ручной постановке ужина. Down удаляет колонку. |
| 00054 | `00054_food_timers.sql` | «Покушать», кухонные таймеры на сервере: `food_timers` (подпись, длительность, `ends_at`, `fired_at`, `cancelled_at`; кто поставил — `user_id`), `food_timer_phones` (телефон участника: notify-сервис Home Assistant и платформа `android`/`ios`), `food_timer_speakers` (колонки пространства для объявления). Down удаляет все три таблицы. |
| 00055 | `00055_food_timer_speaker_id.sql` | «Покушать»: `food_timers.speaker_timer_id` — id таймера в списке таймеров колонки (Home Assistant). Down удаляет колонку. |
| 00056 | `00056_todo_lists.sql` | «Напоминания», списки дел: `todo_lists` (владелец `owner_id`, название), `todo_list_members` (все, у кого есть доступ, вместе с владельцем), `todo_items` (текст, кто добавил, `done_at` и `done_by`). Доступ выдаётся на список, а не на пространство. Down удаляет таблицы. |
| 00057 | `00057_food_pantry_batches.sql` | «Покушать»: `food_pantry_batches` — одно изменение «Дома» ассистентом (`food_pantry_update`): строки до и после (`changes`, jsonb), кто просил, когда отменено (`undone_at`). По этой записи работает «Вернуть как было»; записи старше 30 дней удаляются при следующем изменении. Down удаляет таблицу. |
| 00058 | `00058_instagram_videos.sql` | Видео из Instagram: `instagram_videos` — уже загруженные в Telegram ролики (код поста и слайд, `file_id`, вид файла, готовая подпись), чтобы повторная ссылка отвечала без обращения к Instagram. Таблица общая для всех пользователей: только публичные посты, без сведений о том, кто просил. Down удаляет таблицу. |
| 00059 | `00059_health.sql` | «Здоровье»: `health_profiles` (дата рождения, рост, отметка о болезнях), `health_readings` (замеры давления с пульсом, сахара и веса; обязательные поля каждого вида проверяет `CHECK`, `UNIQUE (user_id, client_id)` защищает от повтора запроса), `health_shares` (кому дневник открыт для чтения). Down удаляет таблицы. |
| 00060 | `00060_user_disabled_modules.sql` | `users.disabled_modules text[] NOT NULL DEFAULT '{}'`: разделы, которые пользователь убрал из меню. Down удаляет колонку. |
| 00061 | `00061_user_mascot.sql` | `users.mascot`: облик Куби; `NULL` — ещё не выбран, WebApp спросит при первом входе. Уже существующие пользователи получают `cat`. Down удаляет колонку. |
| 00062 | `00062_food_timer_messages.sql` | «Покушать»: `food_timers.messages` — сообщения бота о таймере (JSON), чтобы после остановки убрать из них кнопку. Down удаляет колонку. |
| 00063 | `00063_outgoing_messages.sql` | `outgoing_messages` — очередь сообщений в мессенджеры. Down удаляет таблицу вместе с неотправленным. |
| 00064 | `00064_food_ingredient_recipe_count.sql` | «Покушать»: `food_ingredients.recipe_count integer NOT NULL DEFAULT 0` — в скольких видимых главных рецептах каталога есть продукт (по нему упорядочены подсказки поиска продуктов); миграция заполняет значения, дальше их пересчитывают импорт и переключение источника. Down удаляет колонку. |
| 00065 | `00065_food_proposal_undo.sql` | «Покушать», отмена предложений (DESIGN §7): `food_proposals.undo jsonb NULL` — что изменило применение (до и после по каждой строке; `NULL` у применённых раньше, их вернуть нельзя), `food_proposals.undo_result jsonb NULL` — сколько вернули и что пропустили; статусы `status` и `personal_status` получают `undone`. Down переводит `undone` в `applied`/`dropped` и удаляет колонки. |
| 00066 | `00066_food_default_units.sql` | «Покушать»: проставляет всем продуктам сида проверенные `food_ingredients.suggest_unit`/`suggest_qty` (по имени; `food seed` дальше держит их в актуальном виде) и добавляет `food_pantry_items.unit_typed_at` — когда человек сам выбрал единицу строки (старые строки остаются `NULL`). Там, где покупная «шт» не равна рецептурной (чеснок, зелень, банки маслин), добавляет в `unit_grams` ключ `shop`. Down удаляет колонку и ключ и возвращает прежние 17 пинов. |

Нумерация не переиспользуется: следующая миграция — `00067_<тема>.sql`.
`make check` сверяет, что каждый файл из `internal/store/migrations/*.sql`
упомянут в этом документе.

### Как написать миграцию

1. Создайте `internal/store/migrations/NNNNN_<тема>.sql` со следующим номером.
2. Добавьте `-- +goose Up`, изменения и `-- +goose Down` с обратными
   действиями; многострочные операторы оборачивайте
   `-- +goose StatementBegin` / `-- +goose StatementEnd`.
3. Примените локально: `make migrate` (или `bin/cublyverse migrate up`);
   `serve` делает это сам при старте.
4. Проверьте откат на одноразовой базе: `goose` умеет `down`, но в продакшене
   откат схемы — это восстановление дампа, а не Down-миграция.
5. Любая миграция должна безопасно применяться к непустой базе: новые таблицы,
   nullable-колонки или `NOT NULL` с `DEFAULT`. Долгие индексы —
   `CREATE INDEX CONCURRENTLY` с `-- +goose NO TRANSACTION`.

## Запросы

- SQL живёт в `internal/store/queries/*.sql` с директивами `-- name: Имя :one`
  (`:many`, `:exec`, `:execrows`).
- `make gen` перегенерирует `internal/store/db`; сгенерированный код руками не
  правится.
- Параметры и результаты — типы `sqlc` (`pgtype.UUID`, `pgtype.Timestamptz`,
  `[]byte` для `bytea`). Идентификаторы форматируются в строку и обратно
  хелперами `internal/auth` (`formatUUID`, `parseUUID`).
- Несколько изменений в одной транзакции — `store.Store.InTx(func(q *db.Queries) error)`.
- Каждый запрос данных ограничен владельцем (`user_id` / `PrincipalID`). Нет
  запроса «дай всё», который потом фильтруется в коде.

### Как добавить запрос

1. Допишите запрос в тематический файл `internal/store/queries/*.sql`:

   ```sql
   -- name: GetReminder :one
   SELECT * FROM reminders
   WHERE id = $1
     AND user_id = $2;
   ```

   `:one` — ровно одна строка, `:many` — список, `:exec` — без результата,
   `:execrows` — количество изменённых строк.

2. `make gen-go` (или `make gen`) — sqlc перегенерирует
   `internal/store/db/*.sql.go`.
3. Вызовите метод из сервиса: `q.GetReminder(ctx, db.GetReminderParams{...})`.
4. Если нужна транзакция, используйте `store.InTx(func(q *db.Queries) error)`.
5. Сгенерированный пакет не правьте: изменение SQL — это изменение
   `queries/*.sql`, а не Go-файла.

## Таблицы

### `users`

Пользователь SSO. Источник истины об аккаунте.

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | `PrincipalID` всей системы (бот, API, MCP) |
| `oidc_issuer` | `text` | issuer провайдера |
| `oidc_subject` | `text` | subject провайдера |
| `email`, `display_name` | `text` | последние полученные claims (могут быть `NULL`) |
| `delivery_mode` | `text` | куда идут напоминания: `telegram`, `matrix`, `telegram_then_matrix` (по умолчанию) или `all` |
| `disabled_modules` | `text[]` | разделы, скрытые из меню: `reminders`, `craft`, `food`, `health`; по умолчанию пусто |
| `mascot` | `text` | облик Куби: `cat`, `cube`, `bunny`, `bear`, `frog`, `chick`; `NULL` — ещё не выбран |
| `created_at`, `updated_at` | `timestamptz` | |

Ограничение `UNIQUE (oidc_issuer, oidc_subject)` — ключ пользователя. Второй
аккаунт SSO не может «занять» существующего пользователя.

### `messenger_bindings`

Проверенная привязка аккаунта мессенджера к пользователю.

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | |
| `user_id` | `uuid` → `users` | владелец |
| `platform` | `text` | `telegram` или `matrix` |
| `remote_user_id` | `text` | id внутри мессенджера |
| `conversation_id` | `text` | чат для доставки (у Telegram равен `remote_user_id`) |
| `verified_at` | `timestamptz` | когда пользователь подтвердил привязку |
| `metadata` | `jsonb` | запас для платформенных деталей |
| `created_at`, `updated_at` | `timestamptz` | |

`UNIQUE (platform, remote_user_id)`: аккаунт мессенджера принадлежит ровно
одному пользователю. Перепривязка к другому SSO-аккаунту **переносит** строку
(`ON CONFLICT … DO UPDATE SET user_id = …`), а не создаёт вторую.

### `interactions`

Реестр действий и выборов, которые бот показал в чате.

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | |
| `token_hash` | `bytea` | sha256 непрозрачного токена (Telegram `callback_data`) |
| `platform`, `conversation_id`, `message_id`, `action_key` | `text` | ключ сообщения (Matrix: событие + эмодзи) |
| `action_id`, `choice_id`, `option_id` | `text` | смысл действия |
| `expected_user_id` | `text` | какой аккаунт мессенджера вправе нажать |
| `principal_id` | `uuid` → `users` | необязательное ограничение на SSO-аккаунт |
| `payload` | `text` | непрозрачные данные действия (до 512 байт), возвращаются в событие |
| `expires_at` | `timestamptz` | TTL действия (по умолчанию 24 часа) |
| `created_at` | `timestamptz` | |

Две формы адресации: по токену или по ключу сообщения. Уникальные индексы
`UNIQUE (token_hash)` и `UNIQUE (platform, conversation_id, message_id,
action_key)` не мешают друг другу, потому что в PostgreSQL `NULL` считается
различным: у строки-токена ключ сообщения пуст, у строки-сообщения пуст
`token_hash`. Токен хранится только как sha256.

`expected_user_id` проверяет адаптер (id внутри мессенджера), `principal_id` —
рантайм после `Resolve` (SSO-аккаунт). Второе переживает перепривязку
мессенджера и не даёт подтвердить чужое напоминание. `payload` нужен потому,
что Telegram ограничивает `callback_data` 64 байтами: идентификаторы
напоминания и срабатывания хранятся здесь и приходят в `ActionEvent.Payload`.
Внешний ключ на `users` удаляет действия пользователя вместе с аккаунтом.

```sql
-- 00006_interaction_principal_payload.sql
ALTER TABLE interactions
    ADD COLUMN principal_id uuid REFERENCES users (id) ON DELETE CASCADE,
    ADD COLUMN payload text NOT NULL DEFAULT '';
```

Миграция только добавляющая: существующие строки получают `principal_id = NULL`
(без ограничения) и пустой payload.

### `sessions`

Сессии WebApp и браузера.

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | |
| `token_hash` | `bytea` | sha256 токена, сам токен не хранится |
| `user_id` | `uuid` → `users` | владелец |
| `kind` | `text` | `bearer` (Mini App) или `cookie` (браузер) |
| `expires_at` | `timestamptz` | срок жизни |
| `last_used_at` | `timestamptz` | обновляется не чаще раза в минуту |
| `revoked_at` | `timestamptz` | выставлено `logout` |
| `created_at` | `timestamptz` | |

Проверка сессии — один запрос: `revoked_at IS NULL AND expires_at > now()`.
Поэтому отзыв действует мгновенно и на всех репликах.

### `api_tokens`

Персональные токены (PAT) для MCP, скриптов и автоматизации. Токен — это
`cv_pat_` + 32 случайных байта в URL-safe base64; в базе лежит только sha256.

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | идентификатор для отзыва |
| `user_id` | `uuid` → `users` | владелец, `ON DELETE CASCADE` |
| `name` | `text` | название 1..80 символов, видно в WebApp |
| `token_prefix` | `text` | первые 8 символов после маркера (`cv_pat_<prefix>…`) |
| `token_hash` | `bytea` | sha256 токена, `UNIQUE`; plaintext не хранится |
| `scopes` | `text[]` | выданные области доступа (`profile:read`, `reminders:read`, `reminders:write`) |
| `expires_at` | `timestamptz` | срок или `NULL` (бессрочно) |
| `last_used_at` | `timestamptz` | обновляется не чаще раза в минуту |
| `revoked_at` | `timestamptz` | выставлено отзывом; строка остаётся как история |
| `created_at` | `timestamptz` | |

Проверка токена — один запрос по `token_hash`:

```sql
WHERE token_hash = $1
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > now())
```

Поэтому отзыв и истечение срока действуют мгновенно на всех репликах.
`UNIQUE (token_hash)` делает коллизии невозможными, а поиск по хешу — это
константное по времени сравнение на уровне индекса: сам секрет нигде не
сравнивается побайтово.

`scopes` намеренно хранится строками: реестр scope-ов живёт в коде
(`internal/auth.Scopes`), и новая область не требует миграции. Ограничения
`CHECK` следят за непустым названием и хотя бы одной областью.

`token_prefix` — не секрет, а метка: по ней пользователь узнаёт строку в
WebApp. Реестр `api_tokens` чистится фоновой задачей `auth.cleanup`: отозванные
строки удаляются через 30 дней (`DeleteRevokedAPITokens`), просроченные
остаются видимыми, пока не отозваны.

### `auth_pending`

Незавершённые входы: ожидание OIDC, страница подтверждения привязки.

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | |
| `state_hash` | `bytea` | sha256 state из URL |
| `status` | `text` | `pending_oidc` → `awaiting_confirmation` → `completed` |
| `flow` | `text` | `bind` (привязка мессенджера) или `browser` (вход в браузере) |
| `nonce` | `text` | OIDC nonce |
| `verifier` | `text` | PKCE code verifier (нужен провайдеру, удаляется вместе со строкой) |
| `platform`, `remote_user_id`, `conversation_id` | `text` | что привязываем |
| `return_to` | `text` | относительный путь возврата в браузере |
| `user_id` | `uuid` → `users` | SSO-аккаунт, прошедший OIDC |
| `confirm_token_hash` | `bytea` | sha256 одноразового токена подтверждения |
| `init_data_verified_at` | `timestamptz` | когда `initData` Telegram совпал с привязкой |
| `expires_at` | `timestamptz` | 10 минут от создания (или от перехода к подтверждению) |
| `created_at`, `updated_at` | `timestamptz` | |

Строка создаётся ботом или страницей входа и живёт до завершения либо
истечения срока; просроченные удаляет фоновый job `auth.cleanup`.

### `reminders`

Правило напоминания: что сказать, когда и как часто повторять. Владелец —
`users.id`, а не аккаунт мессенджера, поэтому напоминание переживает
перепривязку Telegram или Matrix. Семантика расписания и переходов состояния —
в [FEATURES.md](FEATURES.md).

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | |
| `user_id` | `uuid` → `users` | владелец, `ON DELETE CASCADE` |
| `message` | `text` | текст напоминания, 1..1500 символов |
| `timezone` | `text` | IANA-имя, в котором трактуется время |
| `schedule_kind` | `text` | `once`, `daily`, `weekly`, `monthly` или `yearly` |
| `schedule_days` | `smallint[]` | 1..7 для `weekly`, 1..31 для `monthly` по числам; пусто у остальных видов |
| `interval_count` | `integer` | каждые N дней/недель/месяцев/лет, 1..1000; отсчёт от `start_date` |
| `month_week_position` | `smallint` | для месячного правила «n-й день недели»: 1..4 или `-1` (последний) |
| `month_weekday` | `smallint` | день недели для `month_week_position`, 1..7 |
| `start_date` | `date` | первый возможный день в `timezone`; дата разового напоминания |
| `end_kind` | `text` | `none`, `until` (по `end_date`) или `count` (по `end_count`) |
| `end_date` | `date` | последний разрешённый день для `until` |
| `end_count` | `integer` | всего срабатываний для `count` |
| `occurrences_fired` | `integer` | сколько срабатываний уже было; сбрасывается при правке |
| `finished_at` | `timestamptz` | когда подтвердили последнее срабатывание конечного правила |
| `time_hhmm` | `text` | локальное время `HH:MM`, 24 часа |
| `repeat_minutes` | `integer` | интервал повтора, 1..1440 |
| `enabled` | `boolean` | выключенное напоминание не планируется |
| `next_due_at` | `timestamptz` | ближайшее срабатывание в UTC; `NULL` у выключенного, завершённого или исчерпанного |
| `last_error` | `text` | последняя ошибка доставки, очищается после успешной отправки |
| `lock_until` | `timestamptz` | аренда планировщика (M3-3) |
| `created_at`, `updated_at` | `timestamptz` | |

Ограничения (`CHECK`) дублируют правила сервиса, чтобы некорректная строка не
могла появиться в обход кода: длина сообщения считается в символах
(`char_length`), `time_hhmm` соответствует регулярному выражению
`^([01][0-9]|2[0-3]):[0-5][0-9]$`, `repeat_minutes` в диапазоне 1..1440,
`interval_count` — 1..1000, `schedule_kind` — одно из пяти значений.
`schedule_days` непуст и является подмножеством 1..7 для `weekly` и 1..31 для
месячного правила по числам; у `monthly` с `month_week_position` дни пусты, а
позиция и день недели заполнены парой. `end_kind` согласован с `end_date` и
`end_count`, `occurrences_fired` неотрицателен.

Индексы:

- `reminders_due_idx` — частичный по `next_due_at` (`WHERE enabled AND
  next_due_at IS NOT NULL`): планировщик выбирает только должные включённые
  напоминания;
- `reminders_user_idx` — `(user_id, created_at)` для списка пользователя.

### `reminder_occurrences`

История срабатываний: одно сообщение, которое ждёт подтверждения, и все его
повторы. Активное срабатывание у напоминания не больше одного, и это
гарантирует база, а не только код:

```sql
-- 00007_reminders.sql
CREATE UNIQUE INDEX reminder_occurrences_active_uidx
    ON reminder_occurrences (reminder_id)
    WHERE status = 'active';
```

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | |
| `reminder_id` | `uuid` → `reminders` | `ON DELETE CASCADE` вместе с правилом |
| `scheduled_at` | `timestamptz` | когда срабатывание было должно, UTC |
| `first_sent_at` | `timestamptz` | когда ушло первое сообщение |
| `repeat_count` | `integer` | сколько сообщений отправлено, включая первое (в чате показывается `repeat_count - 1` повтор) |
| `next_repeat_at` | `timestamptz` | когда следующий повтор, UTC |
| `status` | `text` | `active`, `completed` или `cancelled` |
| `completed_at` | `timestamptz` | когда пользователь подтвердил |
| `deliveries` | `jsonb` | ссылки на отправленные сообщения (по умолчанию `[]`) |
| `created_at`, `updated_at` | `timestamptz` | |

Кроме частичного уникального индекса есть `reminder_occurrences_repeat_idx`
(`next_repeat_at`, только `active`) для поиска должных повторов и
`reminder_occurrences_reminder_idx` (`reminder_id, scheduled_at DESC`) для
истории.

Состояния: `active` → `completed` (подтверждение) или `active` → `cancelled`
(правка либо выключение правила). Подтверждённое и отменённое срабатывание
остаются в таблице как история; удаление напоминания удаляет их каскадом.

Формат `deliveries` — массив объектов, по одному на доставленное сообщение:

```json
[
  {
    "platform": "telegram",
    "remote_user_id": "42",
    "conversation_id": "42",
    "message_id": "1017",
    "user_id": "0b0f…",
    "firing": 1767603600000000
  }
]
```

Ссылок ровно столько, сколько дошедших сообщений сейчас ждут подтверждения:
дошедший повтор заменяет прежние ссылки своего получателя (`user_id`; `firing` —
время срабатывания или повтора в микросекундах, у старых записей обоих полей нет),
а прежние сообщения удаляются. Поэтому
подтверждение редактирует актуальное сообщение, а не устаревшее. Кнопка
«✅ Выполнено» несёт `<reminder_id>:<occurrence_id>` в `interactions.payload`,
поэтому идентификатор срабатывания генерируется заранее, а строка вставляется в
одной транзакции с постановкой сообщения в очередь.

`reminders.lock_until` — аренда планировщика: тик ставит `now + 55 секунд` в
короткой транзакции и снимает её во второй транзакции, которая пишет результат.
Запись проверяет `lock_until` и `updated_at` из момента аренды, поэтому
опоздавший рабочий не перезаписывает состояние и не двигает `next_due_at`,
которое уже пересчитал более свежий тик или правка пользователя.

### `outgoing_messages`

Очередь сообщений в мессенджеры (`internal/outbox`; правила — в
[ARCHITECTURE.md](ARCHITECTURE.md), «Очередь сообщений»). Завершённые строки
хранятся 7 дней, их текст стирается сразу.

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | он же transaction id в Matrix |
| `seq` | `bigint` | порядок внутри полосы |
| `user_id` | `uuid` → `users` | получатель; `ON DELETE CASCADE` |
| `routes` | `text[]` | аккаунты `мессенджер:remote_user_id`: первый — текущий, остальные запасные |
| `platform` | `text` | мессенджер первого маршрута (вычисляемая); с `user_id` образует полосу |
| `kind` | `text` | `send`, `edit` или `delete` |
| `payload` | `jsonb` | `unibot.Message` |
| `sent` | `jsonb` | ссылка на сообщение: что править или что отправлено |
| `dedupe_key`, `dedupe_slot` | `text`, `integer` | ключ от повторной постановки и номер копии; уникальны с `user_id` |
| `group_key` | `text` | новое сообщение группы заменяет ждущие старые |
| `topic`, `ref` | `text` | обработчик фичи и его ссылка |
| `status` | `text` | `pending`, `delivered` (дошло, фича ещё не записала), `done`, `failed`, `superseded` |
| `attempts`, `next_attempt_at`, `last_error` | | повторы |
| `expires_at` | `timestamptz` | после этого попытки прекращаются |
| `locked_until` | `timestamptz` | аренда отправляющего процесса |
| `created_at`, `finished_at` | `timestamptz` | |

### `legacy_reminders_import`

Комната ожидания напоминаний старого n8n-бота «Cubly Reminder». Старая система
хранила напоминание за Telegram user id, новая — за SSO-пользователем, поэтому
импорт хранит правило вместе с аккаунтом, которому оно принадлежало, и
превращает строку в настоящее напоминание в момент привязки Telegram
(`docs/MIGRATION_FROM_N8N.md`).

| Колонка | Тип | Смысл |
|---|---|---|
| `id` | `uuid` | |
| `source_reminder_id` | `text` | `reminder_id` старой строки; `UNIQUE` — повторный импорт того же экспорта ничего не дублирует |
| `telegram_user_id` | `text` | `user_id` старого бота; по нему строку забирает привязка |
| `message` | `text` | текст напоминания |
| `timezone` | `text` | IANA-имя |
| `schedule_kind` | `text` | `weekly` или `monthly` |
| `schedule_days` | `smallint[]` | 1..7 или 1..31 |
| `time_hhmm` | `text` | `HH:MM` |
| `repeat_minutes` | `integer` | 1..1440 |
| `enabled` | `boolean` | выключенное правило остаётся выключенным и после импорта |
| `claimed_by` | `uuid` → `users` | кому уже присвоено; `NULL` — ждёт привязки |
| `claimed_at` | `timestamptz` | когда присвоено |
| `created_at` | `timestamptz` | |

Хранится только правило. Состояние в полёте старого воркфлоу
(`awaiting_confirmation`, `occurrence_id`, `current_message_id`, `lock_token`,
`lock_until`, счётчики) не переносится: присвоенное напоминание создаётся через
сервис `reminders` и начинает жизнь заново — `next_due_at` считается от текущего
момента, активных срабатываний нет.

Присвоение (`ClaimLegacyReminders`) — одна транзакция на аккаунт:

```sql
-- 00009_legacy_reminders_import.sql + queries/legacy_reminders_import.sql
WITH pending AS (
    SELECT id FROM legacy_reminders_import
    WHERE telegram_user_id = $2 AND claimed_by IS NULL
    ORDER BY created_at, id
    FOR UPDATE SKIP LOCKED
)
UPDATE legacy_reminders_import l
SET claimed_by = $1, claimed_at = now()
FROM pending
WHERE l.id = pending.id
RETURNING l.*;
```

`FOR UPDATE SKIP LOCKED` вместе с `claimed_by IS NULL` не даёт двум
одновременным привязкам (или привязке и повторному импорту) создать одно и то
же напоминание дважды: второй претендент не получает ни одной строки. Создание
напоминаний идёт в той же транзакции, поэтому «присвоено, но не создано» не
бывает. Само присвоение выполняется после коммита привязки: сбой импорта не
должен отменять вход, строки просто остаются ждать.

`claimed_by` объявлен как `ON DELETE SET NULL`: удаление пользователя не
уничтожает историю импорта, а строки снова становятся доступны для привязки.

Индекс `legacy_reminders_import_telegram_idx` (`telegram_user_id`) обслуживает
поиск строк одного аккаунта.

## Связи

```text
users (PrincipalID)
  ├── 1─* messenger_bindings      user_id, ON DELETE CASCADE
  ├── 1─* sessions                user_id, ON DELETE CASCADE
  ├── 1─* api_tokens              user_id, ON DELETE CASCADE
  ├── 1─* auth_pending            user_id, ON DELETE CASCADE, NULL пока вход не дошёл до OIDC
  ├── 1─* interactions            principal_id, ON DELETE CASCADE, NULL — действие без ограничения
  ├── 1─* reminders               user_id, ON DELETE CASCADE
  ├── 1─1 health_profiles         user_id, ON DELETE CASCADE
  ├── 1─* health_readings         user_id, ON DELETE CASCADE
  ├── *─* health_shares           owner_id и viewer_id, ON DELETE CASCADE
  └── 1─* legacy_reminders_import claimed_by, ON DELETE SET NULL (строка снова ждёт привязки)

reminders
  └── 1─* reminder_occurrences    reminder_id, ON DELETE CASCADE
                                  активное срабатывание — не больше одного (частичный UNIQUE)
```

`messenger_bindings (platform, remote_user_id)` и
`legacy_reminders_import.source_reminder_id` — естественные уникальные ключи:
аккаунт мессенджера принадлежит одному пользователю, а повторный импорт того же
экспорта не создаёт дублей. `api_tokens.token_hash`, `sessions.token_hash` и
`interactions.token_hash` уникальны, потому что это sha256 секрета.

## Правила обратной совместимости

1. Только добавляющие изменения в одном релизе: новая таблица, новая
   nullable-колонка, новый индекс `CREATE INDEX CONCURRENTLY` для больших
   таблиц.
2. Удаление и переименование — двумя шагами: сначала код перестаёт
   использовать колонку, в следующем релизе она удаляется.
3. `NOT NULL` добавляется с `DEFAULT` или после заполнения данных.
4. Ограничения (`UNIQUE`, `CHECK`, внешние ключи) добавляются отдельной
   миграцией, чтобы проще было откатить.
5. Любая миграция должна быть безопасна при повторном запуске `serve`: goose
   применяет только новые версии, но код старта не должен зависеть от
   «свежести» схемы.

## Бэкап и восстановление

```bash
# дамп
pg_dump --format=custom --no-owner --dbname "$DATABASE_URL" > cublyverse.dump

# восстановление в чистую базу
createdb cublyverse_restore
pg_restore --no-owner --dbname cublyverse_restore cublyverse.dump
cublyverse migrate status
```

В `deploy/docker-compose.yml` данные лежат в томе `pgdata`. Бэкап тома — это
бэкап базы, но консистентный дамп надёжнее: перед `pg_dump` не нужен останов
сервиса, а `pg_restore` даёт предсказуемую схему.

Секретов в базе нет: токены сессий, state и confirm-токены хранятся как sha256,
`initData` не сохраняется. PKCE verifier — единственный краткоживущий секрет
(до 10 минут), он удаляется вместе со строкой `auth_pending`.

## Тесты

- Юнит-тесты не требуют базы.
- Интеграционные тесты (`internal/store`, `internal/auth`,
  `internal/interaction/postgres`, `internal/features/reminders`) поднимают
  `postgres:17` через testcontainers. Нужен Docker; без него тесты пропускаются
  с `t.Skip`.
- `go test ./...` — полный прогон, `make check` — то же плюс линтеры и
  проверки генерации.
