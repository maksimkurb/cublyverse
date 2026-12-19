# client-tools-proxy (плагин Hermes)

Плагин Hermes, который даёт клиентам OpenAI-совместимый маршрут **с пробросом клиентских tools**.
Штатный `/v1/chat/completions` Hermes игнорирует `tools` и `tool_choice` (запрос идёт в цикл агента
Hermes), а этот маршрут пересылает тело запроса провайдеру, который Hermes уже выбрал, и возвращает
`tool_calls` клиенту.

| Маршрут | Назначение |
|---|---|
| `POST /v1/proxy/chat/completions` | чат с `tools`, `tool_choice`, историей `role: tool`, `stream` |
| `GET /v1/proxy/capabilities` | `{"client_tools": true, ...}` — по нему Cublyverse находит плагин |

Оба маршрута работают и под `/p/<profile>/...`. Ключ тот же, что у API-сервера Hermes
(`API_SERVER_KEY` профиля); без ключа плагин отвечает 401.

## Установка

```sh
cp -r docs/hermes-plugins/client-tools-proxy ~/.hermes/plugins/
hermes plugins enable client-tools-proxy
hermes gateway restart        # маршруты монтируются только при старте
```

На сервере Hermes должен быть включён API-сервер (`API_SERVER_ENABLED=true`, `API_SERVER_KEY`).
Cublyverse в режиме `FOOD_AGENT_TOOLS=auto` сам находит плагин и отправляет в него голосовой диалог.

## Провайдеры

- `chat_completions` (OpenRouter, DeepSeek, GLM, Kimi и т. п.): тело и ответ идут как есть, стрим настоящий.
- `anthropic_messages` и `codex_responses` (на opencode-go: `claude-`, `minimax-`, `qwen`, `gpt-`, `grok-`,
  `muse-spark`): через адаптеры Hermes (`agent.auxiliary_client`). Адаптеры не стримят, поэтому при
  `stream: true` готовый ответ отдаётся одним SSE-потоком.
- Остальные режимы (Bedrock и т. п.): 501.

## Настройки

`plugins.entries.client-tools-proxy.settings` в `config.yaml`: `provider` (id провайдера Hermes,
например `opencode-go`; пусто — из `config.yaml`), `default_model`, `model_aliases`
(`hermes-agent`, `hermes` означают «модель по умолчанию»), `allow_model_override`, `timeout_s`,
`max_body_bytes`.

## Ограничения

- Цикл агента Hermes (скиллы, память, свои инструменты) на этих маршрутах не работает.
- Плагин использует внутренние функции Hermes (`hermes_cli.runtime_provider.resolve_runtime_with_fallback`,
  `agent.auxiliary_client`); после обновления Hermes запустите тесты ниже. Если функция переехала,
  прокси отвечает 503/502, остальной шлюз не затронут.

## Тесты

```sh
cd docs/hermes-plugins/client-tools-proxy
uv run --no-project --with aiohttp --with httpx python test_proxy.py
uv run --no-project --with aiohttp --with httpx python test_adapters.py
```
