# API и вход

HTTP-слой описан в `api/openapi.yaml` (OpenAPI 3.0.3). Спецификация — source of
truth: из неё генерируются Go-сервер и TypeScript-клиент.

## Конвейер

```text
api/openapi.yaml ──┬─ oapi-codegen ───────→ internal/httpapi/gen (strict server + типы)
                   └─ openapi-typescript ─→ web/src/api/schema.d.ts
зарегистрированные MCP-инструменты ───────→ docs/MCP.md (блок между маркерами)
```

- `make gen` запускает оба генератора, `sqlc` и переписывает сгенерированный
  блок `docs/MCP.md`.
- `make check` через `scripts/check-gen.sh` перегенерирует всё и падает, если
  содержимое изменилось: забыть `make gen` нельзя.
- `make check` также запускает `cublyverse docs api --check`: каждая операция
  обязана иметь `operationId`, `summary`, `description` и объявленный тег, а
  каждая схема и её поле — `description`. Проверка работает офлайн, без
  зависимостей и без базы.
- Живая документация: `/api/docs` (Swagger UI), сама спецификация —
  `/api/openapi.yaml`. Swagger UI грузится с CDN, поэтому странице нужен
  интернет; сама спецификация доступна всегда.
- Сгенерированный код (`internal/httpapi/gen`, `web/src/api/schema.d.ts`,
  `internal/store/db`) не правится руками.

### Как добавить операцию

1. Добавить путь в `api/openapi.yaml`: `operationId`, `summary`,
   `description`, тег, `security`, ответы со схемами, примеры у полей.
2. `make gen` — обновляются strict-интерфейс, типы и TS-клиент.
3. Реализовать метод в `internal/httpapi/<feature>.go` (тонкий адаптер:
   разобрать запрос, вызвать сервис, отобразить ошибку). Не забыть добавить
   зависимость в `httpapi.Deps` (`internal/httpapi/server.go`) и передать её в
   `internal/app/app.go`.
4. Для PAT осознанно решить, доступна ли операция токену: маппинг
   `patPermission` в `internal/httpapi/session.go` по умолчанию оставляет новую
   операцию только для сессии.
5. Добавить тест в `internal/httpapi` или в интеграционные тесты сервиса.
6. Обновить `docs/API.md` и, если появились переменные окружения,
   `.env.example` и `docs/DEPLOY.md`. Полный рецепт фичи, включая миграцию,
   сервис, бота и MCP, — в [`ADDING_A_FEATURE.md`](ADDING_A_FEATURE.md).

### Группы операций

| Тег | Операции | Назначение |
|---|---|---|
| `system` | `GET /health` | версия и живость HTTP-процесса; без аутентификации. |
| `identity` | `GET /me`, `PATCH /me` | профиль, привязки, способ доставки напоминаний (`delivery_mode`) и возможности сервера (`features.food_voice`, пока всегда `false`). |
| `auth` | `POST /auth/logout`, `POST /auth/telegram` | сессия браузера/Mini App; HTML-страницы входа живут вне спецификации. |
| `reminders` | `GET/POST /reminders`, `GET/PUT/DELETE /reminders/{id}`, `POST /reminders/{id}/complete` | правила напоминаний и подтверждение активного срабатывания. |
| `tokens` | `GET/POST /tokens`, `DELETE /tokens/{id}` | персональные токены для MCP и скриптов; только сессия. |
| `connections` | `GET /connections`, `DELETE /connections/{id}` | приложения, подключённые через OAuth (MCP-клиенты); только сессия. Протокольные адреса `/oauth/*` и `/.well-known/*` в OpenAPI не входят: они описаны в `docs/MCP.md`. |
| `workspaces` | `GET/POST /workspaces`, `PATCH/DELETE /workspaces/{id}`, `GET/POST /workspaces/{id}/members`, `DELETE /workspaces/{id}/members/{user_id}`, `GET /workspaces/{id}/member-candidates` | общие пространства и их участники; только сессия. |
| `craft` | `GET /workspaces/{id}/reference`, `POST /workspaces/{id}/categories`, `PUT/DELETE /workspaces/{id}/categories/{ref_id}`, `POST /workspaces/{id}/manufacturers`, `PUT/DELETE /workspaces/{id}/manufacturers/{ref_id}`, `POST /workspaces/{id}/units`, `PUT/DELETE /workspaces/{id}/units/{ref_id}`, `PUT /workspaces/{id}/catalog-sources`, `GET/POST /workspaces/{id}/catalog`, `GET/PUT/DELETE /workspaces/{id}/catalog/{item_id}`, `POST /workspaces/{id}/catalog/{item_id}/link`, `GET /workspaces/{id}/inventory`, `PUT/PATCH/DELETE /workspaces/{id}/inventory/{item_id}`, `POST /workspaces/{id}/inventory/{item_id}/adjust`, `GET/POST /workspaces/{id}/wishlist`, `PATCH/DELETE /workspaces/{id}/wishlist/{wish_id}`, `POST /workspaces/{id}/wishlist/{wish_id}/links`, `DELETE /workspaces/{id}/wishlist/{wish_id}/links/{link_id}`, `POST /workspaces/{id}/wishlist/{wish_id}/bought`, `GET/POST /workspaces/{id}/projects`, `GET/PATCH/DELETE /workspaces/{id}/projects/{project_id}`, `PUT/DELETE /workspaces/{id}/projects/{project_id}/materials/{item_id}`, `POST /workspaces/{id}/projects/{project_id}/materials/{item_id}/use`, `POST /workspaces/{id}/projects/{project_id}/shortage-to-wishlist` | каталог, запасы, wishlist и проекты пространства; только сессия. |

Все операции, кроме `GET /health` и `POST /auth/telegram`, требуют
`bearerAuth` или `cookieAuth`; `POST /auth/logout` тоже работает без сессии,
потому что идемпотентен. `/auth/*`-страницы (OIDC, подтверждение привязки)
описаны ниже, но не входят в `api/openapi.yaml`, потому что отдают HTML, а не
JSON.

Пробы инфраструктуры не входят в спецификацию: `GET /healthz` (процесс жив,
текстовый `ok`) и `GET /readyz` (`200 {"status":"ok"}` или `503` при
недоступной базе). Их использует Docker healthcheck и оркестратор, а не клиент
API.

### Базовый URL и ошибки

Все операции — под `/api/v1`. Ошибка всегда JSON:

```json
{"code": "not_found", "message": "Страница не найдена"}
```

`code` стабилен и является частью контракта, `message` — человеческий текст на
русском и может меняться.

| `code` | Когда |
|---|---|
| `bad_request` | тело или параметры не разбираются, неизвестный часовой пояс |
| `unauthorized` | нет сессии или она недействительна; неизвестный, просроченный или отозванный PAT |
| `forbidden` | сессия есть, но действие запрещено (CSRF-правило, недостаточный scope токена, PAT на сессионной операции) |
| `conflict` | состояние не позволяет действие (например, нет активного срабатывания) |
| `invalid_init_data` | подпись, формат или срок `initData` Telegram |
| `unavailable` | функция не сконфигурирована (например, нет `TELEGRAM_BOT_TOKEN`) |
| `not_found` | неизвестный путь |
| `internal` | паника или непредвиденная ошибка |

Страницы входа используют тот же формат JSON для `POST /auth/telegram/verify` и
добавляют два кода:

| `code` | Когда |
|---|---|
| `identity_mismatch` | `initData` принадлежит не тому Telegram-аккаунту, для которого создана ссылка входа (`403`). |
| `link_expired` | ссылка входа/подтверждения истекла или уже использована (`410`). |

## Модель аутентификации

Один вид сессии — непрозрачный токен из 32 случайных байт. В PostgreSQL
хранится только sha256; отзыв мгновенный. Два транспорта:

| Транспорт | Кто использует | Заголовок | Срок |
|---|---|---|---|
| `bearerAuth` | Telegram Mini App | `Authorization: Bearer <token>` | 24 часа |
| `cookieAuth` | браузер | cookie `cv_session` | 30 дней |

Правила:

- Bearer-сессия принимается только из заголовка, cookie-сессия — только из
  cookie; перепутать их нельзя.
- Cookie: `HttpOnly`, `SameSite=Lax`, `Secure`, если `PUBLIC_BASE_URL`
  начинается с `https://`, `Path=/`.
- Изменяющие запросы с cookie-сессией обязаны иметь
  `Content-Type: application/json` (иначе `403`). Это вместе с `SameSite=Lax`
  закрывает CSRF: HTML-форма не может отправить такой тип.
- `POST /api/v1/auth/logout` отзывает сессию и возвращает `Set-Cookie` с
  истёкшей cookie. Операция идемпотентна: без сессии тоже `204`.

Экраны, которые не являются JSON API, живут под `/auth/*` и описаны ниже.

## Персональные токены (PAT)

Внешние клиенты — MCP-сервер, скрипты, CI — не имеют cookie-сессии, поэтому
ходят с персональным токеном:

```http
Authorization: Bearer cv_pat_…
```

| Свойство | Значение |
|---|---|
| формат | `cv_pat_` + 43 символа URL-safe base64 (32 случайных байта) |
| хранение | в БД только sha256 и видимый префикс (8 символов после маркера) |
| выдача | `POST /api/v1/tokens`, plaintext возвращается **один раз** |
| срок | 1..365 дней или бессрочно (`expires_in_days: null`) |
| отзыв | `DELETE /api/v1/tokens/{id}`, действует мгновенно на всех репликах |
| `last_used_at` | обновляется не чаще раза в минуту на токен |

Области доступа (scopes) проверяются middleware по операции:

| Scope | Операции |
|---|---|
| `profile:read` | `GET /me` (выдаётся неявно при любом другом scope) |
| `reminders:read` | `GET /reminders`, `GET /reminders/{id}` |
| `reminders:write` | `POST/PUT/DELETE /reminders`, `POST /reminders/{id}/complete` |

Операции тегов `workspaces` и `craft` доступны только интерактивной сессии:
`patPermission` не маппит их на области токена, поэтому токен получает `403`.
MCP-доступ к складу идёт через `/mcp` с областями `craft:read`/`craft:write`
(`docs/MCP.md`). Области `food:read` и `food:propose` («Покушать») тоже только
для MCP: в `patPermission` нет записи для `/food`, поэтому HTTP-маршруты
модуля с токеном дают `403`.

Пространства принадлежат мини-аппу (`app`: `warehouse`, `reminders` или `food`).
`GET /workspaces?app=…` фильтрует список, `POST /workspaces` требует `app`.
У напоминания есть `space_id`, `author_id` и `recipient_ids`;
`GET /reminders?space_id=…` показывает одно пространство.

Правила:

- неизвестный, просроченный и отозванный токен неотличимы: все дают `401`;
- недостаточная область — `403 forbidden` с общим `Error`; какой scope нужен,
  написано в документации операции, а не в тексте ошибки;
- токен **не может** управлять токенами (`GET/POST /tokens`,
  `DELETE /tokens/{id}`) и менять профиль (`PATCH /me`): эти операции
  сессионные и отвечают токену `403`. Утёкший токен не может выдать себе новый
  или расширить права;
- неудачные попытки аутентификации по PAT ограничены в памяти процесса: 20
  попыток на remote IP с восстановлением по одной за 2 секунды; успешный запрос
  очищает корзину. Это базовая защита базы от перебора, полноценный rate
  limiting — на reverse proxy;
- cookie-сессия и PAT не взаимозаменяемы: cookie принимается только из cookie,
  PAT — только из `Authorization`.

Операции тега `tokens`:

| Метод и путь | Назначение |
|---|---|
| `GET /tokens` | все токены пользователя, включая отозванные и истёкшие |
| `POST /tokens` | создать токен (`201`, plaintext в ответе один раз) |
| `DELETE /tokens/{id}` | отозвать; повторный отзыв — no-op, чужой id — `404` |

Секрет не попадает ни в список, ни в логи. Потерянный токен не
восстанавливается: его отзывают и создают новый.

## Вход из Telegram Mini App

```text
Mini App ──POST /api/v1/auth/telegram {init_data}──────────────→ сервер
   │                                                              │
   │   подпись HMAC(bot token), auth_date ≤ 24 ч, user.id          │
   │                                                              │
   ├─ привязка есть → {status:"ok", token, expires_at, user}       │
   └─ привязки нет → {status:"link_required", link_url}            │
```

- `init_data` — строка `Telegram.WebApp.initData`. Проверяются HMAC с токеном
  бота и свежесть `auth_date` (24 часа). Неверная подпись, чужой бот и
  просроченная дата неотличимы: `401 invalid_init_data`.
- Telegram user id берётся только из подписанных данных. Поэтому `link_url`
  создаётся для реального владельца аккаунта, а не для того, кого прислал
  клиент.
- `link_url` — адрес страницы входа. Внутри Mini App по нему нужно переходить в
  том же webview (`window.location.assign`), тогда `initData` остаётся
  доступным на следующей странице.

## Привязка мессенджера (страницы `/auth/*`)

Привязка — двухшаговый процесс. Без второго шага SSO-аккаунт жертвы мог бы
привязаться к мессенджеру атакующего: ссылку входа легко переслать.

```text
бот: «Войти» (OpenApp)
   │
   ▼
GET /auth/login?state=…            ← state из PG, TTL 10 минут
   │  Telegram: страница грузит telegram-web-app.js и отправляет initData
   ▼
POST /auth/telegram/verify {state, init_data}
   │  подпись + совпадение user.id с ожидающей привязкой
   │  иначе 403 identity_mismatch, дальше не пускаем
   ▼
302 на OIDC-провайдера (PKCE S256 + nonce)
   │
   ▼
GET /auth/callback?code=…&state=…
   │  обмен кода, проверка nonce, UpsertFromOIDC → users
   │  Telegram: без init_data_verified_at привязка не продолжается
   ▼
страница подтверждения (state + одноразовый confirm-токен)
   │
   ▼
POST /auth/confirm (form: state, token)
   │  сравнение sha256(token) в постоянном времени, атомарный переход
   │  состояния, затем привязка в одной транзакции
   ▼
«✅ Аккаунт привязан» + сообщение в чат
```

Свойства:

- `state`, confirm-токен, nonce и PKCE verifier — по 32 случайных байта.
  State и confirm-токен хранятся как sha256; сравнение confirm-токена —
  `crypto/subtle`.
- Одноразовость обеспечивает PostgreSQL: переходы статусов
  (`pending_oidc` → `awaiting_confirmation` → `completed`) выполняются
  условным `UPDATE … WHERE status = … RETURNING`. Повторный callback, повторный
  POST подтверждения и повторный `verify` получают `410`.
- Страница подтверждения показывает платформу, id мессенджера и имя
  SSO-аккаунта; до нажатия «Привязать» строки в `messenger_bindings` нет.
- После подтверждения бот отправляет в чат «✅ Аккаунт привязан» и кнопку
  «Открыть приложение» (`OnLinked` в `internal/app`).

### Страницы

| Метод и путь | Назначение |
|---|---|
| `GET /auth/login` | Старт входа в браузере; `return_to` — относительный путь |
| `GET /auth/login?state=…` | Продолжение входа из бота или Mini App |
| `GET /auth/callback` | Возврат от OIDC-провайдера |
| `POST /auth/telegram/verify` | Проверка `initData` для ожидающей Telegram-привязки |
| `POST /auth/confirm` | Подтверждение привязки (form: `state`, `token`) |

`GET /auth/login`, `GET /auth/callback` и результат `POST /auth/confirm`
отдают HTML на русском, не кэшируются (`Cache-Control: no-store`) и запрещают
отправку `Referer` (`Referrer-Policy: no-referrer`), чтобы state не утекал
провайдеру. `POST /auth/telegram/verify` — исключение: это JSON-эндпоинт,
который вызывает страница входа из Mini App.

### `return_to`

Принимается только относительный путь этого сайта: `/app/`,
`/app/?tab=reminders`. Отклоняются абсолютные URL, `//host`, `/\host`,
`scheme:`, управляющие символы и значения длиннее 2048 байт. Иначе `400`:
искать открытый редирект не придётся.

### Вход из браузера

`GET /auth/login?return_to=/app/` → OIDC → callback ставит cookie-сессию и
отвечает `303` на `return_to` (по умолчанию `/app/`). Привязки мессенджера при
этом не создаются.

## Сессии в WebApp

- Mini App держит токен в памяти и отправляет `Authorization: Bearer …`.
  Каждое открытие приложения присылает свежий `initData` и получает новую
  сессию; старые отзываются по сроку.
- Браузер ничего не знает о токене: cookie `HttpOnly` ставится на callback.
- `GET /api/v1/me` возвращает профиль и привязки, `PATCH /api/v1/me` меняет
  часовой пояс (IANA-имя, проверяется через `time.LoadLocation`).
- Как WebApp хранит токен, повторяет запрос после `401` и показывает экраны
  входа — в [WEBAPP.md](WEBAPP.md).

## Напоминания

Операции тега `reminders`. Семантика расписания, состояние срабатывания и
правило перехода на летнее время — в [FEATURES.md](FEATURES.md).

| Метод и путь | Назначение |
|---|---|
| `GET /reminders` | список напоминаний пользователя с активными срабатываниями |
| `POST /reminders` | создать напоминание (`201`), `repeat_minutes` по умолчанию 10, `enabled` — `true` |
| `GET /reminders/{id}` | одно напоминание |
| `PUT /reminders/{id}` | полная замена правила; пропущенное поле не сохраняется |
| `DELETE /reminders/{id}` | удалить напоминание вместе с историей (`204`) |
| `POST /reminders/{id}/complete` | подтвердить активное срабатывание |

Все операции требуют сессию (`bearerAuth` или `cookieAuth`) и работают только с
напоминаниями её владельца. Чужой идентификатор и несуществующий неотличимы:
оба дают `404 not_found`.

Правила, которые проверяет сервис (`ValidationError` → `400 bad_request` с
русским текстом в `message`):

- сообщение 1..1500 символов (руны, пробелы по краям обрезаются);
- `repeat_minutes` 1..1440;
- `interval` 1..1000 (по умолчанию 1) — каждые N дней/недель/месяцев/лет;
- `weekly` — хотя бы один день 1..7 (Пн=1); `monthly` — либо дни месяца 1..31,
  либо пара `month_week_position` (1..4 или `-1` = последний) и
  `month_weekday` (1..7); `once`, `daily` и `yearly` дней не имеют;
- `start_date` — дата `ГГГГ-ММ-ДД`; по умолчанию сегодня в часовом поясе
  напоминания; для `once` это дата единственного срабатывания, для `yearly` —
  месяц и день годовщины;
- `end_kind`: `none` (по умолчанию), `until` с `end_date` не раньше
  `start_date`, или `count` с `end_count` 1..10000;
- время строго `HH:MM`, 24 часа, с ведущим нулём;
- часовой пояс — существующее IANA-имя (`Local` запрещён).

Старые клиенты, которые присылают только `schedule_kind` `weekly`/`monthly`,
`schedule_days` и `time`, работают как раньше: `interval` считается равным 1,
`end_kind` — `none`, `start_date` — сегодня в часовом поясе.

Ответы и семантика:

- `next_due_at` — ближайшее срабатывание в UTC, `null` у выключенного,
  завершённого или исчерпанного напоминания. При создании и правке оно считается
  от текущего времени: если время сегодня уже прошло, срабатывание будет в
  следующий подходящий день;
- `PUT` отменяет активное срабатывание (старое сообщение больше не актуально),
  пересчитывает `next_due_at` и сбрасывает `occurrences_fired`; `enabled: false`
  очищает `next_due_at`;
- `POST .../complete` подтверждает активное срабатывание и отвечает `200` с
  напоминанием без `active_occurrence`. Если подтверждать нечего (ещё не
  срабатывало, уже подтверждено или отменено правкой) — `409 conflict`;
- конечное правило (`once`, `until` или `count`) после подтверждения последнего
  срабатывания получает `finished: true`, `enabled: false` и `next_due_at: null`;
  в приложении оно показано как «завершено»;
- у напоминания не больше одного активного срабатывания, это гарантирует
  частичный уникальный индекс в БД;
- при переводе часов вперёд несуществующее локальное время сдвигается вперёд на
  длину «дырки», при переводе назад повторяющееся время срабатывает один раз, в
  первое совпадение;
- cookie-сессия обязана присылать `Content-Type: application/json` у всех
  изменяющих запросов, включая `DELETE` и `complete` без тела, иначе `403
  forbidden`.


## Пространства

Пространство (workspace) — именованное место, все участники которого имеют
одинаковые права на его данные. Пользователь может состоять в нескольких
пространствах. Приглашений по ссылке нет: участника добавляют, выбирая
пользователя, который хотя бы раз входил в Cublyverse.

| Метод и путь | Назначение |
|---|---|
| `GET /workspaces` | пространства пользователя, по имени |
| `POST /workspaces` | создать (`201`); создатель становится первым участником |
| `PATCH /workspaces/{id}` | переименовать (`name`, 1..80 символов) |
| `DELETE /workspaces/{id}` | удалить пространство со всеми данными (`204`) |
| `GET /workspaces/{id}/members` | участники с `avatar_url` (Gravatar) |
| `POST /workspaces/{id}/members` | добавить участника (`user_id`); повторное добавление — успех |
| `DELETE /workspaces/{id}/members/{user_id}` | убрать участника; себя — «выйти» |
| `GET /workspaces/{id}/member-candidates?query=` | кто ещё может войти; фильтр по имени или e-mail |

Правила:

- чужое пространство неотличимо от несуществующего: `404 not_found`;
- последнего участника удалить нельзя — `409 conflict`, удаляйте пространство;
- у участников и кандидатов есть `avatar_url` — Gravatar от e-mail с
  identicon-фолбэком;
- добавление уже состоящего участника идемпотентно.

## Каталог и запасы

Операции тега `craft`. Категории (со своими полями), производители и единицы у
каждого склада свои, официальные каталоги подключаются к складу. Позиция
каталога либо общая (её пишут скраперы, менять нельзя), либо своя для склада.

| Метод и путь | Назначение |
|---|---|
| `GET /workspaces/{id}/reference` | категории, производители, единицы и официальные каталоги склада |
| `POST …/categories`, `PUT/DELETE …/categories/{ref_id}` | категории и их поля (`text`, `number`, `bool`, `select`); занятую позициями удалить нельзя |
| `POST …/manufacturers`, `PUT/DELETE …/manufacturers/{ref_id}` | свои производители; официальные только читаются |
| `POST …/units`, `PUT/DELETE …/units/{ref_id}` | единицы; переименование переносится в свои позиции и категории |
| `PUT /workspaces/{id}/catalog-sources` | подключённые официальные каталоги (`dmc`, `preciosa`) |
| `GET /workspaces/{id}/catalog?category=&manufacturer=&q=&color=&only_in_stock=&limit=&offset=` | поиск по общему каталогу и частным позициям; в ответе остаток пространства. `color=#RRGGBB` (в запросе `%23RRGGBB`) оставляет позиции с цветом, ближайшие первыми (расстояние в OKLab) |
| `POST /workspaces/{id}/catalog` | создать частную позицию (`201`) |
| `GET/PUT/DELETE /workspaces/{id}/catalog/{item_id}` | одна позиция; менять и удалять можно только частную |
| `POST /workspaces/{id}/catalog/{item_id}/link` | связать частную позицию с каталожной: остаток переезжает, частная запись удаляется |
| `GET /workspaces/{id}/inventory?category=&manufacturer=&q=&color=&max_qty=&limit=&offset=` | запасы пространства; `color` работает как в каталоге |
| `PUT /workspaces/{id}/inventory/{item_id}` | поставить точное количество (пересчёт) |
| `POST /workspaces/{id}/inventory/{item_id}/adjust` | изменить на `delta`: плюс — добавить, минус — списать |
| `PATCH /workspaces/{id}/inventory/{item_id}` | заменить `location` и `notes` строки запаса |
| `DELETE /workspaces/{id}/inventory/{item_id}` | убрать со склада; позиция каталога остаётся |

Ответы об ошибках:

| Ошибка сервиса | HTTP |
|---|---|
| `workspace.ErrNotFound`, `craft.ErrNotFound` | `404 not_found` |
| `workspace.ValidationError`, `craft.ValidationError` | `400 bad_request`, текст на русском в `message` |
| `craft.ErrReadOnly` | `403 forbidden` |
| `craft.ErrInsufficientStock` | `409 conflict` |

Списание больше остатка — `409 conflict`; строка запаса создаётся при первом
изменении, поэтому «добавить на склад» — это `adjust` с положительной дельтой.
Единицы частной и целевой позиции при связывании должны совпадать, иначе
`400 bad_request`.

## Настройки «Покушать»

Пути под `/api/v1/workspaces/{id}/food`, только сессия пользователя (токен —
`403`); чужое пространство, пространство другого приложения и неверный id —
`404`.

| Метод и путь | Что |
|---|---|
| `GET /prefs` | Общие настройки (посуда, приёмы по будням и выходным, порции, лимиты времени, кухни, порядок отделов, часовой пояс, `onboarded_at`) со значениями по умолчанию и список `members`: аллергии, «не ем» и «не люблю» каждого текущего участника. `notes` и `notify` не отдаются. |
| `PATCH /prefs` | Меняет только присланные поля (последняя запись побеждает, версий нет). Коды проверяются по справочникам; кухня `other` не выбирается и не исключается; кухня в `cuisines_avoid` уходит из `cuisines_prefer` и наоборот. `servings_auto: true` возвращает порции к числу участников, `onboarded: true` ставит `onboarded_at`. Любой участник. |
| `GET /prefs/me`, `PATCH /prefs/me` | Личное: аллергены (14 кодов), «не ем», «не люблю» (id подтверждённых продуктов), `notify` (частично), заметки, `onboarded_at`. Только своё; метода правки чужого нет. |
| `DELETE /prefs/me/notes/{nid}` | Забыть свою заметку; нет такой или чужая — `404`. |

Ошибка значения — `400 bad_request`. Когда участник уходит (или его удаляют),
`workspace.Service.OnMemberRemoved` запускает хук food в той же транзакции:
личные настройки и оценки ушедшего удаляются, общее (план, избранное,
комментарии, «Дома», «Купить») остаётся. Удаление пространства вызывает тот же
хук для каждого участника.

## «Дома» («Покушать»)

Пути под `/api/v1/workspaces/{id}/food/pantry`, только сессия (токен — `403`).

| Метод и путь | Что |
|---|---|
| `GET /pantry` | Все строки по местам и названиям. У строки: `ingredient_id`/`ingredient_name` (`null` — «не распознано»), `qty`, `unit`, `level` (`have`, `low`, `out`), `location` (`fridge`, `freezer`, `pantry`), `expires_on`, флаги `expiring_soon` (осталось 0–3 дня) и `expired` (срок прошёл; по часовому поясу пространства), `purchase_id`. |
| `POST /pantry` | Строка текстом: название сопоставляется со справочником (или берётся присланный `ingredient_id`). По умолчанию `level = have`; место по отделу (`frozen` — морозилка, `produce`, `dairy`, `meat_fish` — холодильник, остальное и нераспознанное — шкаф); срок — сегодня + `default_shelf_days`. Количество 0 ставит `out`. `id` строки может прислать клиент: повтор возвращает ту же строку, чужой `id` — `409 id_taken`. |
| `PATCH /pantry/{pid}` | Меняет присланные поля (последняя запись побеждает); новое название сопоставляется заново; `clear: [qty, unit, expires_on]` обнуляет. `qty = 0` ставит `out`, положительное количество у `out` возвращает `have`. Нет строки — `404 row_deleted`, ничего не создаётся. Повтор с тем же `op_id` ничего не меняет. |
| `POST /pantry/{pid}/adjust` `{op_id, delta}` | Относительное изменение количества, не ниже 0 (два параллельных «+1» дают +2); `op_id` с другой операцией — `409 op_conflict`; нет строки — `404 row_deleted`. |
| `DELETE /pantry/{pid}` | Удаляет строку; уже удалённая — тоже `204`. |

«Есть дома» для рецептов считает `food.Service.HaveAtHome` (его вызывает поиск
F3-1): по каждому рецепту — сколько строк ингредиентов «есть», «мало» и «нет»
и доля «есть». Базовый продукт «есть», пока у него нет строки `out`;
просроченные строки не считаются; нераспознанные строки «Дома» и нераспознанные
ингредиенты рецепта не считаются никогда.

## Поиск и карточка («Покушать»)

Пути под `/api/v1/workspaces/{id}/food/recipes`, только сессия (токен —
`403`); чужое пространство, пространство другого приложения и неверный id —
`404`.

| Метод и путь | Что |
|---|---|
| `GET /recipes?q=&cuisine=&max_min=&labels=&meal=&all_equipment=&have_min=&cursor=&limit=` | Поиск по каталогу (главные версии групп дублей) и рецептам пространства. Слова запроса приводятся к виду индекса (`ё` → `е`) и сопоставляются с названием/описанием (полнотекст и триграммы) и со справочником продуктов (синонимы, затем триграммы): «свекла», «свёкла» и «буряк» находят одно и то же, запрос из нескольких продуктов находит рецепты со всеми. Без `q` порядок — `rating_bayes`, с `q` — оценка из ранга полнотекста, доли найденных продуктов и `rating_bayes`. Одна карточка на группу («ещё N варианта» — `variants_count`). Фильтры: `cuisine` (код), `max_min` (рецепты без времени не проходят), `labels` (`fiber_high,low_fat` через запятую), `meal` (`breakfast`, `lunch`, `dinner`, `snack` — в типы блюд), `have_min` (доля «есть дома» от 0 до 1). Рецепты без посуды пространства по умолчанию скрыты и посчитаны в `hidden_by_equipment`; `all_equipment=false` показывает их с `missing_equipment`. Рецепты с аллергеном или «не ем» любого участника, с неопознанным ингредиентом при чьей-то аллергии и группы с небезопасной главной версией в поиске не появляются никогда. У каждой строки ответа — `have_have`/`have_total`/`have_share`. Пагинация курсором (`next_cursor`, `limit` 1–50, по умолчанию 20). |
| `GET /recipes/{rid}?servings=` | Карточка под порции (по умолчанию — порции пространства): количества в списке ингредиентов масштабированы, КБЖУ — на порцию и не меняются. У каждой строки — `have`/`low`/`none` и готовый текст (`display`: «450 г», «2½ ст. л.», «по вкусу»). Шаги, посуда (`missing_equipment` — чего не хватает), ярлыки, ссылка `source_url`, другие версии группы (`variants`), доля «есть дома». Небезопасный рецепт открывается с `unsafe_for` и `warning`; рецепт отключённого источника — с `source_disabled` и пометкой «источник отключён». Неверные порции (не 1–24) — `400 bad_request`, чужой или нет такого рецепта — `404`. |

Фото клиент берёт из `image_proxy_url` (и у рецепта, и у шагов): подписанный
адрес imageproxy (`/api/v1/images?u=…&s=…`), у povarenok —
`food/placeholder.svg` (сайт отвечает 403, поэтому в каталоге MVP фото нет:
ничего не хранится и не запрашивается), `null` — показать свою заглушку.
`image_url` — исходный адрес источника (у povarenok всегда `null`). Шаги без
фото заглушки не получают. Кэширование ответа imageproxy — как у позиций
склада (раздел «Прокси картинок» ниже).

## План («Покушать»)

Пути под `/api/v1/workspaces/{id}/food/plan`, только сессия (токен —
`403`); чужое пространство, пространство другого приложения и неверный id —
`404`.

| Метод и путь | Что |
|---|---|
| `GET /plan?week=` | Блюда недели с понедельника по воскресенье: у каждой записи `version`, `unsafe_for` (аллергены и «не ем» каждого, включая новые), `missing_equipment` с `warning` («нет посуды»), `off_schedule` (слот убран из приёмов дня — блюдо остаётся). Записи удалённых рецептов остаются с `recipe_id: null` и старым названием. `summary` считает блюда со `status = planned`: всего, с клетчаткой, нежирные, рыба, бобовые. `week` — понедельник в часовом поясе пространства (по умолчанию — текущая неделя); не понедельник — `400`. |
| `PUT /plan/{day}/{slot} {recipe_id, servings?, version?, allow_allergen?}` | Ставит рецепт каталога или пространства в слот или заменяет блюдо (порции по умолчанию — порции пространства, 1–24; заменённое блюдо снова `planned`). Без посуды ставится с предупреждением; небезопасное для кого-то — `409 unsafe_recipe`, с `allow_allergen: true` («всё равно поставить») ставится с пометкой. Занятый слот без `version` или устаревший `version` — `409 plan_changed` со свежей записью в `current`. Нет такого рецепта — `404`. |
| `DELETE /plan/{day}/{slot}?version=` | Убирает блюдо из слота; пустой слот — тоже `204`. Присланный `version` обязан совпасть, иначе `409 plan_changed` со свежей записью в `current`. |
| `GET /plan/comments?week=`, `POST /plan/comments {day, slot?, text}` | Комментарии недели (старые первыми), каждый с автором; комментарий на день (`slot` нет) или на слот. Текст непустой, до 2000 символов. |
| `DELETE /plan/comments/{cid}` | Удаляет комментарий (любой участник); уже удалённый — `404`. |

## Конфликты «Покушать» (`409 Conflict`)

Общий ответ `components/responses/Conflict` (тело `ConflictError`:
`code`, `message`, необязательный `op_index`, необязательный `current` со
свежей записью плана для `plan_changed`). Коды: `conflict` (устаревший
`version`), `op_conflict` (тот же `op_id` с другой операцией), `pantry_changed`,
`plan_changed`, `unsafe_recipe` (блюдо небезопасно для кого-то, а
`allow_allergen` нет), `id_taken` (присланный клиентом `id` строки занят в
другом пространстве). При конфликте ничего не меняется. Строки, которой уже нет,
соответствует `404 row_deleted`. Сервисные помощники (`food.CheckVersion`,
`AdjustPantryQty`, `SetPantryLevel`, `PatchPantryItem` и аналоги для ручных
строк покупок) принимают `op_id`: повтор с тем же `op_id` ничего не меняет и
возвращает текущую строку; записи `food_applied_ops` старше 8 дней удаляет
задача `food.ops_cleanup` (раз в час, под рекомендательной блокировкой
`store.TryAdvisoryLock`). Маршруты «Дома» описаны выше; маршруты «Купить» появятся с экраном «Купить».

## Прокси картинок

У позиции два адреса фото: `image_url` — исходный (его редактируют и отдают в
MCP), `image_proxy_url` — тот же снимок через сервер. WebApp показывает только
второй, поэтому устройство пользователя не обращается к сайтам магазинов и
производителей.

`GET /api/v1/images?u=…&s=…` (`internal/imageproxy`) не описан в OpenAPI: он
отдаёт файл, а не JSON. Сессия не нужна (`<img>` не может передать Bearer
Mini App): `u` — адрес в base64url, `s` — его HMAC-SHA256 ключом из таблицы
`app_keys`. Чужой адрес без подписи получает `404`, так что открытым прокси
сервер не является; но тот, кому выдали подписанную ссылку, может открыть эту
картинку без входа.

Ссылку на фото своей позиции вводит пользователь, поэтому прокси:

- соединяется только с публичными адресами на портах 80 и 443 — проверяется
  каждый разрешённый IP, в том числе после редиректа; внутренняя сеть,
  loopback и link-local недоступны;
- отдаёт только JPEG, PNG, GIF и WebP, определяя тип по содержимому (SVG не
  отдаётся), не больше 8 МБ, с `nosniff` и `Content-Security-Policy:
  default-src 'none'; sandbox`;
- представляется браузером Chrome, не передаёт cookie и referrer и держит не
  больше 6 загрузок одновременно.

Ошибка загрузки — `502`. Ответ кэшируется браузером на 7 дней; на сервере
картинки не сохраняются.

## Wishlist и проекты

Операции тега `craft` поверх тех же запасов. Wishlist — список покупок
пространства: позиция каталога или свободный текст, желаемое количество,
приоритет 0..2, статус `wanted`/`ordered`/`bought` и несколько ссылок на
магазины. Проект — план материалов: для каждой позиции хранятся плановое и
использованное количество, остаток и дефицит.

| Метод и путь | Назначение |
|---|---|
| `GET /workspaces/{id}/wishlist?status=wanted\|ordered\|bought\|all` | список покупок; по умолчанию `wanted`; у позиции каталога виден остаток |
| `POST /workspaces/{id}/wishlist` | добавить позицию каталога (`catalog_item_id`) или свободный текст (`title`) |
| `PATCH /workspaces/{id}/wishlist/{wish_id}` | заменить количество, приоритет, заметку и статус |
| `DELETE /workspaces/{id}/wishlist/{wish_id}` | удалить запись вместе со ссылками |
| `POST /workspaces/{id}/wishlist/{wish_id}/links` | добавить ссылку на магазин: `url`, `shop_name`, `price`, `currency`, `in_stock` |
| `DELETE /workspaces/{id}/wishlist/{wish_id}/links/{link_id}` | убрать ссылку |
| `POST /workspaces/{id}/wishlist/{wish_id}/bought` | отметить купленным; `add_to_stock` добавляет количество в запасы |
| `GET/POST /workspaces/{id}/projects` | список проектов и создание |
| `GET /workspaces/{id}/projects/{project_id}` | проект с материалами: `qty_planned`, `qty_used`, остаток и `shortage` |
| `PATCH/DELETE /workspaces/{id}/projects/{project_id}` | переименовать/изменить заметки; удалить вместе с планом |
| `PUT /workspaces/{id}/projects/{project_id}/materials/{item_id}` | задать или очистить (`qty_planned: null`) план материала |
| `DELETE /workspaces/{id}/projects/{project_id}/materials/{item_id}` | убрать материал из плана |
| `POST /workspaces/{id}/projects/{project_id}/materials/{item_id}/use` | списать `qty` со склада и увеличить использованное |
| `POST /workspaces/{id}/projects/{project_id}/shortage-to-wishlist` | добавить положительные дефициты в wishlist |

Правила:

- позиция каталога может быть в статусе `wanted` только одна: повторное
  добавление — `400 bad_request` («Позиция уже в wishlist»);
- ссылка должна начинаться с `http://` или `https://`, цена не может быть
  отрицательной; валюта хранится в верхнем регистре;
- `bought` с `add_to_stock` добавляет желаемое количество в запасы в той же
  транзакции; повторный вызов на уже купленной записи остаток не меняет, а
  свободный текст в запасы не попадает;
- `shortage = max(0, qty_planned - qty_used - stock)`; материал без плана
  дефицита не имеет;
- `use` списывает остаток и увеличивает `qty_used` одной транзакцией: если
  запаса не хватает — `409 conflict` и ничего не меняется;
- `shortage-to-wishlist` возвращает только добавленные этой операцией записи;
  уже находящиеся в `wanted` материалы пропускаются, поэтому повторный вызов
  возвращает пустой массив;
- чужое пространство и чужая запись неотличимы от несуществующих: `404`.

Ошибки те же, что у каталога: `ValidationError` → `400 bad_request` с русским
текстом, `craft.ErrNotFound` и `workspace.ErrNotFound` → `404 not_found`,
`craft.ErrInsufficientStock` → `409 conflict`.

## TypeScript-клиент

`web/src/api/client.ts` использует `openapi-fetch` с типами из
`web/src/api/schema.d.ts`. Адреса относительные (`/api/v1`), потому что и
WebApp, и API отдаёт один бинарник; в dev-режиме Vite проксирует `/api` и
`/auth` на бэкенд.

## Ограничения

- Rate limiting на `/auth/*` и остальной API — в бэклоге (`docs/PLAN.md` §7);
  для PAT работает базовая корзина неудачных попыток (см. выше).
- Вход Element-виджета через Matrix OpenID — в бэклоге.
- OAuth 2.1 для MCP — в бэклоге; на M5 используется PAT (`docs/MCP.md`).
