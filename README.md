# Synapse

Synapse — портал научной группы. Пользователи регистрируются самостоятельно и вступают в проекты по приглашению владельца. Участники входят в JupyterHub через портал по OpenID Connect и видят доступные им проекты через браузер, REST и MCP. Закрытые страницы проектов можно создавать и редактировать через портал и REST, читать через портал, REST и MCP.

## Локальный запуск

Требуется Docker с Compose v2. Команды выполняются из корня репозитория.

```sh
(
  umask 077
  printf 'POSTGRES_PASSWORD=%s\nJUPYTERHUB_CLIENT_SECRET=%s\n' \
    "$(openssl rand -hex 32)" "$(openssl rand -hex 32)" > deployments/.env
)
docker compose --env-file deployments/.env -f deployments/compose.yaml up --build -d --wait
```

Сгенерируйте `deployments/.env` один раз. Docker Compose хранит PostgreSQL и состояние JupyterHub в именованных томах. Миграции goose применяются при запуске портала.

Для первого запуска используйте чистую PostgreSQL 18. [Миграция `00001_schema.sql`](internal/database/migrations/00001_schema.sql) создаёт базовую схему. Goose затем применяет `00002_pages_revision.sql`, сохраняя существующие страницы. Если том использовался с миграциями, предшествовавшими единой базовой схеме, запустите Compose с новым именем проекта через `-p synapse-fresh`, чтобы создать отдельный том.

1. Откройте [портал](http://portal.localhost:8080/) и нажмите **Create an account**. Зарегистрируйте две учётные записи в отдельных сессиях браузера. Имя начинается со строчной латинской буквы и содержит от 3 до 32 строчных латинских букв, цифр или знаков подчёркивания. Пароль должен содержать от 12 до 128 байт.
2. Войдите под первой учётной записью, откройте **Projects**, создайте проект и отправьте приглашение по имени второго пользователя.
3. Войдите под второй учётной записью в независимой сессии браузера. Приглашение появится в **Projects → Invitations**. Примите его. Портал откроет проект и добавит его в список доступных.
4. На странице профиля нажмите **Open JupyterHub**. Откроется [Hub Home](http://hub.localhost:8000/hub/home). Hub использует имя `u_<sub>`, где `sub` совпадает с **Account ID** на странице портала. Этот же идентификатор хранится в `users.id` как UUID. Для новых учётных записей PostgreSQL генерирует UUIDv7. Портал передаёт идентификатор строкой из 32 символов без дефисов. Повторный ввод пароля не требуется.

Локальный стенд слушает только loopback. Используйте адреса из инструкции, чтобы браузер, портал и Hub видели одинаковый issuer. Chromium разрешает имена `.localhost` в loopback, а для Hub имя `portal.localhost` задано как DNS-алиас в сети Compose. Callback зарегистрирован как `http://hub.localhost:8000/hub/oauth_callback`.

### Выход

Кнопка **Sign out** отзывает серверную сессию портала и связанные с ней коды и access tokens. Браузер затем посещает `/hub/logout`. Hub очищает свою сессию в этом браузере и возвращает пользователя на страницу входа портала.

- Портал. Повторный запрос к `/api/me` со старой cookie должен получить 401.
- JupyterHub. Повторное открытие `/hub/home` в том же браузере должно привести к форме входа портала.
- Прямой выход из Hub завершает сессию Hub. Пока сессия портала действует, следующая попытка входа в Hub снова проходит через SSO.
- Эта цепочка требует, чтобы браузер дошёл до Hub. Выход из остальных браузеров и OIDC Back-Channel Logout выходят за пределы стенда. Демонстрация заканчивается на Hub Home, запуск notebook-серверов отключён.

### Перезапуск

```sh
curl -fsS http://portal.localhost:8080/keys > /tmp/synapse-jwks-before.json
docker compose --env-file deployments/.env -f deployments/compose.yaml restart db
docker compose --env-file deployments/.env -f deployments/compose.yaml up -d --wait db
docker compose --env-file deployments/.env -f deployments/compose.yaml restart portal hub
docker compose --env-file deployments/.env -f deployments/compose.yaml up -d --wait
curl --retry 20 --retry-connrefused --retry-delay 1 -fsS \
  http://portal.localhost:8080/ready > /dev/null
curl -fsS http://portal.localhost:8080/keys | diff /tmp/synapse-jwks-before.json -
```

Повторите вход существующим участником. `docker compose … down` сохраняет тома. Для чистого запуска используйте новый проект через `-p` после остановки предыдущего стенда.

## Проверки

### Сервер и PostgreSQL

```sh
docker run --rm -d --name synapse-test-db -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=synapse -e POSTGRES_PASSWORD=test-only postgres:18-bookworm
until docker exec synapse-test-db pg_isready -U synapse; do sleep 1; done
SYNAPSE_TEST_DATABASE_URL='postgres://synapse:test-only@127.0.0.1:55432/synapse?sslmode=disable' make test
docker stop synapse-test-db
```

Каждый тест создаёт собственную схему. Проверяются 401 и 403, ротация сессии, CSRF, точный redirect URI, PKCE S256, истечение и однократное потребление кода при параллельном обмене, подпись и nonce ID token, userinfo, сохранение ключа и пользователя, отзыв сессии и токена после выхода. Для проектов проверяются персональные списки, разные роли пользователя в двух проектах, полномочия владельца и администратора, принятие приглашения и его гонка с отзывом. Для страниц проверяются формы, чтение и запись в пределах проекта, конфликт двух редакций, оба порядка гонки сохранения с отзывом и чтение записанной правки через MCP. Без `SYNAPSE_TEST_DATABASE_URL` интеграционные тесты PostgreSQL пропускаются.

После изменения SQL перегенерируйте запросы командой `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0 generate`.

### Chromium и JupyterHub

Запустите проверку с работающим стендом. Два участника самостоятельно регистрируются через форму портала. Тестовые учётные записи остаются в базе до удаления тестового тома.

```bash
browser_deps="$(mktemp -d)"
npm install --prefix "$browser_deps" playwright@1.56.1
"$browser_deps/node_modules/.bin/playwright" install chromium
NODE_PATH="$browser_deps/node_modules" node scripts/browser-check.cjs
```

При установленном Chrome можно задать `SYNAPSE_BROWSER_CHANNEL=chrome` вместо установки Chromium.

### Chromium и страницы проекта

Запустите портал и PostgreSQL. Установите Playwright по инструкции выше и выполните:

```sh
NODE_PATH="$browser_deps/node_modules" node scripts/pages-browser-check.cjs
```

Сценарий регистрирует владельца, редактора и читателя в независимых браузерных сессиях. Он проверяет создание, навигацию, вывод текста, конфликт правок и закрытие доступа после отзыва членства. Для установленного Chrome задайте `SYNAPSE_BROWSER_CHANNEL=chrome`, для другого origin — `SYNAPSE_TEST_PORTAL_URL`. Тестовые записи остаются в БД.

### REST и MCP для проектов и страниц

Стенд публикует Streamable HTTP на [`/mcp`](http://portal.localhost:8080/mcp). Клиент узнаёт адрес сервера авторизации и scopes `projects:read` и `pages:read` через [метаданные ресурса](http://portal.localhost:8080/.well-known/oauth-protected-resource/mcp). Для ручного подключения заранее зарегистрируйте точный callback клиента. В Compose есть публичный клиент `synapse-local-mcp` с callback `http://127.0.0.1:8765/callback`. Для него клиент должен сам слушать этот адрес.

1. Отправьте пользователя в `/authorize` с `response_type=code`, данными регистрации, случайным `state`, PKCE S256 и `resource=http://portal.localhost:8080/mcp`. Передайте нужный scope или оба через пробел (`scope=projects:read%20pages:read`). Портал покажет запрошенные разрешения на экране согласия.
2. Проверьте `state` в callback и обменяйте код через `POST /oauth/token`, указав тот же `resource`, тот же callback и исходный `code_verifier`.
3. Передайте access token в заголовке `Authorization: Bearer …` при вызове инструментов. `list_projects` требует `projects:read` и возвращает тот же список, что `GET /api/projects`. `get_page` принимает `{"page_id":"<id>"}`, требует `pages:read` и возвращает те же поля, что `GET /api/projects/{project}/pages/{page}`. Отзыв членства применяется к следующему вызову с уже выданным токеном. Выход из портала отзывает связанные токены.

На запущенном стенде можно проверить метаданные и запрос без токена.

```sh
curl -fsS http://portal.localhost:8080/.well-known/oauth-protected-resource/mcp
curl -sS -D - -o /dev/null -X POST http://portal.localhost:8080/mcp
```

Первый запрос возвращает идентификатор ресурса, issuer и поддерживаемые scopes. Второй возвращает `401 Unauthorized` с указателем на метаданные в заголовке `WWW-Authenticate`.

Для проверки всего потока запустите PostgreSQL из раздела «Сервер и PostgreSQL» и выполните команду до остановки контейнера.

```sh
SYNAPSE_TEST_DATABASE_URL='postgres://synapse:test-only@127.0.0.1:55432/synapse?sslmode=disable' \
  go test -race ./internal/portal -run '^TestMCPProjects$' -v
```

Тест получает отдельные OAuth-токены с одним и с двумя scopes, проверяет согласие, ресурс и однократность кода. Он сравнивает проекты и содержимое страницы в REST и MCP, проверяет несовпадающую пару идентификаторов, запрет на чужую страницу и доступ после отзыва членства с тем же токеном. Также проверяются отказ для токена Hub и отзыв токена после выхода из портала.

Отдельный сценарий проверяет тот же поток через Chrome и локальный MCP-клиент на запущенном стенде. Установите Node.js и Playwright по инструкции из раздела «Chromium и JupyterHub». Стандартный callback должен быть свободен на порту 8765. Для проверки отзыва членства подготовьте администратора. Пароль вводится дважды в интерактивном терминале без эха.

```sh
docker compose --env-file deployments/.env -f deployments/compose.yaml exec portal synapse create-admin admin
```

```bash
read -rsp 'Пароль администратора Synapse: ' SYNAPSE_DEMO_ADMIN_PASSWORD
printf '\n'
NODE_PATH="$browser_deps/node_modules" \
  SYNAPSE_DEMO_ADMIN_PASSWORD="$SYNAPSE_DEMO_ADMIN_PASSWORD" \
  node scripts/mcp-browser-check.cjs
unset SYNAPSE_DEMO_ADMIN_PASSWORD
```

Два тестовых участника регистрируются самостоятельно. Скрипт создаёт два проекта, проверяет браузерное согласие и сравнивает ответы MCP с REST до принятия приглашения и после. Затем он проверяет отзыв членства с тем же токеном и отзыв токена после выхода. Тестовые записи остаются в базе. Для запуска с установленным Chrome задайте `SYNAPSE_BROWSER_CHANNEL=chrome`, для другого имени администратора — `SYNAPSE_DEMO_ADMIN`.

Регистрация MCP-клиентов статическая. Добавьте запись с `"mcp":true` в `SYNAPSE_OIDC_CLIENTS`. Этот флаг разрешает запрашивать токен для единственного ресурса `<issuer>/mcp` со scopes `projects:read` и `pages:read`. Без таких записей маршрут MCP отключён.

## Конфигурация и API

| Переменная | Назначение |
| --- | --- |
| `DATABASE_URL` | Строка подключения PostgreSQL |
| `SYNAPSE_LISTEN` | Адрес HTTP-сервера, по умолчанию `:8080` |
| `SYNAPSE_ISSUER` | Канонический origin портала. Для HTTPS сохраняйте исходный Host при проксировании |
| `SYNAPSE_SESSION_TTL` | Срок сессии, по умолчанию `8h` |
| `SYNAPSE_HUB_URL` | Ссылка на Hub |
| `SYNAPSE_HUB_LOGOUT_URL` | Адрес выхода из Hub, опционально |
| `SYNAPSE_OIDC_CLIENTS` | JSON-массив объектов с `id`, `redirect_uris` и опциональными `secret_env`, `mcp` |

Для регистрации клиента добавьте запись в массив. Для конфиденциального клиента `secret_env` указывает имя переменной с секретом. Для публичного клиента опустите `secret_env` и используйте PKCE S256. HTTPS включает `Secure` и префикс `__Host-` для cookie портала. Discovery доступен на `/.well-known/openid-configuration`, JWKS на `/keys`. Клиент Hub использует state из подписанной cookie, проверяет подпись, issuer, audience и nonce ID token и сравнивает `sub` с UserInfo.

`POST /api/register` создаёт обычную учётную запись из JSON с полями `username` и `password` и возвращает 201. Для регистрации получите браузерную cookie и значение поля `csrf` через `GET /register`, затем передайте его в `X-CSRF-Token`. После регистрации войдите через `/login`.

`GET /api/me` возвращает текущий профиль. `POST /api/users` принимает JSON с полями `username` и `password`, требует сессию администратора и заголовок `X-CSRF-Token` со значением скрытого поля `csrf` со страницы профиля. Разрешения проверяются в `internal/acl` по идентификатору пользователя и роли из PostgreSQL. MCP проверяет ресурс access token и scope конкретного инструмента.

### Проекты и членство

Любой вошедший пользователь может создать проект. Создатель становится владельцем. У каждого участника одна роль на проект. Список проектов включает проекты пользователя и проекты, в которых у него есть членство.

| Связь с проектом | Чтение проекта и страниц | Создание и редактирование страниц | Приглашение и смена роли | Отзыв членства |
| --- | --- | --- | --- | --- |
| `viewer` | Да | — | — | — |
| `editor` | Да | Да | — | — |
| Владелец | Да | Да | Да | Да |
| Администратор портала без членства и владения | — | — | — | Да |

Все изменения требуют действующую сессию и заголовок `X-CSRF-Token`.

| Запрос | Результат |
| --- | --- |
| `POST /api/projects` с телом `{"name":"Название проекта"}` | Создаёт проект для текущего пользователя и возвращает его с кодом 201 |
| `GET /api/projects` | Возвращает массив доступных проектов |
| `GET /api/projects/{project}` | Возвращает доступный проект или 404 |
| `POST /api/projects/{project}/invitations` с телом `{"username":"reader","role":"editor"}` | Владелец приглашает зарегистрированного пользователя, ответ 201. Поле `role` можно опустить для `viewer` |
| `GET /api/project-invitations` | Возвращает ожидающие приглашения текущему пользователю с предложенными ролями |
| `POST /api/project-invitations/{invitation}/accept` | Получатель принимает приглашение с сохранённой ролью, ответ 204 |
| `PUT /api/projects/{project}/members/{user}` с телом `{"role":"editor"}` | Владелец меняет роль действующего участника на `viewer` или `editor`, ответ 204. При отсутствии членства возвращается 404 |
| `PUT /api/projects/{project}/members/{user}` с телом `{"permission":"read"}` | Совместимый административный запрос подтверждает действующее членство, ответ 204. Текущая роль сохраняется |
| `DELETE /api/projects/{project}/members/{user}` | Владелец или администратор отзывает членство и отменяет ожидающее приглашение, ответ 204, включая повторный запрос |
| `GET /api/projects/{project}/pages` | Возвращает массив объектов с `id` и `title`, отсортированный по `title` и `id`. Пустой список возвращается как `[]` |
| `POST /api/projects/{project}/pages` | Принимает `title` и `content`, возвращает страницу с кодом 201 и заголовок `Location` |
| `GET /api/projects/{project}/pages/{page}` | Возвращает `id`, `project_id`, `title`, `content` доступной страницы и заголовок `ETag` |
| `PUT /api/projects/{project}/pages/{page}` | Заменяет `title` и `content`. Передайте один сильный `ETag` из ответа на чтение в `If-Match`. Ответ 204, при отсутствии условия 428, при устаревшей редакции 412 |

`{project}`, `{user}`, `{invitation}` и `{page}` передаются в компактном формате UUID из 32 строчных шестнадцатеричных символов. `{user}` соответствует Account ID. Ожидающее приглашение появляется во входящих и даёт доступ после принятия. Повторное приглашение действующему участнику или пользователю с ожидающим приглашением возвращает 409. Принятие использованного, отменённого или чужого приглашения возвращает 404.

Смена роли, принятие приглашения и отзыв используют блокировку строки проекта. Отзыв отменяет ожидающее приглашение и удаляет членство в одной транзакции. Доступ владельца определяется по `projects.owner_id`.

### Закрытая страница на локальном стенде

1. Создайте проект. На его экране нажмите **Create page**, заполните заголовок и текст и сохраните. После сохранения откроется страница чтения. Ссылка **Back to project** ведёт в список страниц.
2. Пригласите второго участника с ролью `viewer` и примите приглашение в его сессии. В списке проекта откройте сохранённую страницу. Для REST используйте `GET /api/projects/{project}/pages/{page}`. С MCP-токеном участника вызовите `get_page`. Поле `result.structuredContent` совпадёт с REST.
3. Сохраните правку из сессии владельца. Читатель увидит новый заголовок и текст в каждом из трёх интерфейсов. При конфликте HTML-форма возвращает 409 и показывает актуальный текст рядом с несохранённым черновиком.
4. Отзовите членство через `DELETE /api/projects/{project}/members/{user}` в сессии владельца или администратора. Повторите чтение с прежней cookie и тем же MCP-токеном. Портал и REST вернут 404, а MCP — результат инструмента с `isError: true` и сообщением `page not found`.

При записи заголовок должен занимать от 1 до 120 символов после обрезки пробелов и помещаться в одну строку. Поле `content` может быть пустым и содержит до 64 КиБ текста в UTF-8. Сервер приводит переносы строк к LF. Невалидный запрос возвращает 400, тело свыше 512 КиБ — 413. Анонимный запрос получает 401. Попытка записи от `viewer` в доступном проекте даёт 403, а неизвестный ресурс, закрытый проект и неверная пара ID проекта и страницы дают 404.

```sh
curl -fsS http://portal.localhost:8080/mcp \
  -H "Authorization: Bearer $MCP_TOKEN" \
  -H 'Accept: application/json, text/event-stream' \
  -H 'Content-Type: application/json' \
  -H 'MCP-Protocol-Version: 2025-11-25' \
  --data '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_page","arguments":{"page_id":"<id страницы>"}}}'
```

Оба запроса вызывают `projects.Service.GetPage`. Сервис получает владельца и актуальное членство через сохранённый `pages.project_id`. Если проект из REST-маршрута отличается от сохранённого, ответ будет 404.
