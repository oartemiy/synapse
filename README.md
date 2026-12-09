# Synapse

Synapse — портал научной группы. Пользователи регистрируются самостоятельно и вступают в проекты по приглашению владельца. Участники входят в JupyterHub через портал по OpenID Connect и видят доступные им проекты через браузер, REST и MCP.

## Локальный запуск

Требуется Docker с Compose v2. Команды выполняются из корня репозитория.

```sh
(
  umask 077
  printf 'POSTGRES_PASSWORD=%s\nJUPYTERHUB_CLIENT_SECRET=%s\n' \
    "$(openssl rand -hex 32)" "$(openssl rand -hex 32)" > deployments/.env
)
docker compose --env-file deployments/.env -f deployments/compose.yaml up --build -d
```

Сгенерируйте `deployments/.env` один раз. Docker Compose хранит PostgreSQL и состояние JupyterHub в именованных томах. Миграции goose применяются при запуске портала.

Схема с UUIDv7 требует пустой БД при переходе с версии, где идентификаторы пользователей, проектов или приглашений хранились в других типах. Запустите отдельный проект Compose с новыми томами. Остановите прежний стенд командой `docker compose --env-file deployments/.env -f deployments/compose.yaml down` и добавьте `-p synapse-fresh` к командам Compose для нового стенда, чтобы запустить новый стенд с отдельными томами.

1. Откройте [портал](http://portal.localhost:8080/) и нажмите **Create an account**. Зарегистрируйте две учётные записи в отдельных сессиях браузера. Имя начинается со строчной латинской буквы и содержит от 3 до 32 строчных латинских букв, цифр или знаков подчёркивания. Пароль должен содержать от 12 до 128 байт.
2. Войдите под первой учётной записью, откройте **Projects**, создайте проект и отправьте приглашение по имени второго пользователя.
3. Войдите под второй учётной записью в независимой сессии браузера. Приглашение появится в **Projects → Invitations**. Примите его. Портал откроет проект и добавит его в список доступных.
4. На странице профиля нажмите **Open JupyterHub**. Откроется [Hub Home](http://hub.localhost:8000/hub/home). Hub использует имя `u_<sub>`, где `sub` совпадает с **Account ID** на странице портала. Этот же идентификатор хранится в `users.id` как UUIDv7. Портал передаёт его строкой из 32 символов без дефисов. Повторный ввод пароля не требуется.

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

Каждый тест создаёт собственную схему. Проверяются 401 и 403, ротация сессии, CSRF, точный redirect URI, PKCE S256, истечение и однократное потребление кода при параллельном обмене, подпись и nonce ID token, userinfo, сохранение ключа и пользователя, отзыв сессии и токена после выхода. Для проектов проверяются персональные списки, самостоятельная регистрация, принятие приглашений, отказ в доступе до принятия, отмена приглашения и отсутствие повторной выдачи при параллельных запросах. Без `SYNAPSE_TEST_DATABASE_URL` PostgreSQL-тест пропускается.

### Chromium и JupyterHub

Запустите проверку с работающим стендом. Два участника самостоятельно регистрируются через форму портала. Тестовые учётные записи остаются в базе до удаления тестового тома.

```bash
browser_deps="$(mktemp -d)"
npm install --prefix "$browser_deps" playwright@1.56.1
"$browser_deps/node_modules/.bin/playwright" install chromium
NODE_PATH="$browser_deps/node_modules" node scripts/browser-check.cjs
```

При установленном Chrome можно задать `SYNAPSE_BROWSER_CHANNEL=chrome` вместо установки Chromium.

### MCP и общий доступ к проектам

Стенд публикует Streamable HTTP на [`/mcp`](http://portal.localhost:8080/mcp). Клиент узнаёт адрес сервера авторизации и scope `projects:read` через [метаданные ресурса](http://portal.localhost:8080/.well-known/oauth-protected-resource/mcp). Для ручного подключения заранее зарегистрируйте точный callback клиента. В Compose есть публичный клиент `synapse-local-mcp` с callback `http://127.0.0.1:8765/callback`. Для него клиент должен сам слушать этот адрес.

1. Отправьте пользователя в `/authorize` с `response_type=code`, данными регистрации, случайным `state`, PKCE S256, `scope=projects:read` и `resource=http://portal.localhost:8080/mcp`. Портал попросит подтвердить доступ к списку проектов.
2. Проверьте `state` в callback и обменяйте код через `POST /oauth/token`, указав тот же `resource`, тот же callback и исходный `code_verifier`.
3. Передайте access token в заголовке `Authorization: Bearer …` при вызове `list_projects`. Список совпадает с `GET /api/projects` для текущего пользователя. Отзыв членства применяется к следующему вызову, а выход из портала отзывает связанные токены.

На запущенном стенде можно проверить метаданные и запрос без токена.

```sh
curl -fsS http://portal.localhost:8080/.well-known/oauth-protected-resource/mcp
curl -sS -D - -o /dev/null -X POST http://portal.localhost:8080/mcp
```

Первый запрос возвращает идентификатор ресурса, issuer и поддерживаемый scope. Второй возвращает `401 Unauthorized` с указателем на метаданные в заголовке `WWW-Authenticate`.

Для проверки всего потока запустите PostgreSQL из раздела «Сервер и PostgreSQL» и выполните команду до остановки контейнера.

```sh
SYNAPSE_TEST_DATABASE_URL='postgres://synapse:test-only@127.0.0.1:55432/synapse?sslmode=disable' \
  go test -race ./internal/portal -run '^TestMCPProjects$' -v
```

Тест проводит двух пользователей через OAuth, проверяет согласие, привязку токена к ресурсу, scope и однократность кода. Он сравнивает результаты REST и MCP, проверяет запрет для токена Hub, отзыв членства и выход из портала.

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

Регистрация MCP-клиентов статическая. Добавьте запись с `"mcp":true` в `SYNAPSE_OIDC_CLIENTS`. Этот флаг разрешает запрашивать токен для единственного ресурса `<issuer>/mcp` со scope `projects:read`. Без таких записей маршрут MCP отключён.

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

`GET /api/me` возвращает текущий профиль. `POST /api/users` принимает JSON с полями `username` и `password`, требует сессию администратора и заголовок `X-CSRF-Token` со значением скрытого поля `csrf` со страницы профиля. Разрешения проверяются в `internal/acl` по идентификатору пользователя и роли из PostgreSQL. MCP использует прикладной сценарий чтения списка проектов и проверяет собственную аудиторию и scope access token.

### Проекты и членство

Любой вошедший пользователь может создать проект. Создатель становится владельцем и сразу видит проект в своём списке. Список включает проекты, в которые пользователь вступил после принятия приглашения, и членство, выданное до обновления. Роль администратора портала сама по себе не даёт права читать чужой проект.

| Запрос | Результат |
| --- | --- |
| `POST /api/projects` с телом `{"name":"Название проекта"}` | Создаёт проект для текущего пользователя и возвращает его с кодом 201 |
| `GET /api/projects` | Возвращает массив доступных проектов |
| `GET /api/projects/{project}` | Возвращает проект или 404, если проект отсутствует либо недоступен |
| `POST /api/projects/{project}/invitations` с телом `{"username":"reader"}` | Владелец создаёт приглашение для зарегистрированного пользователя, ответ 201 |
| `GET /api/project-invitations` | Возвращает ожидающие приглашения текущему пользователю |
| `POST /api/project-invitations/{invitation}/accept` | Получатель принимает приглашение и получает право чтения проекта, ответ 204 |
| `PUT /api/projects/{project}/members/{user}` с телом `{"permission":"read"}` | Администратор обновляет право действующего участника, ответ 204. При отсутствии членства возвращается 404 |
| `DELETE /api/projects/{project}/members/{user}` | Администратор отзывает членство и отменяет ожидающее приглашение, ответ 204, включая повторный запрос |

`{project}` — идентификатор из ответа на создание, `{user}` — Account ID пользователя. API возвращает UUIDv7 для проектов и приглашений в виде 32 шестнадцатеричных символов без дефисов. Ожидающее приглашение не даёт права читать проект через браузер, REST или MCP. Повторная отправка приглашения действующему участнику или пользователю с ожидающим приглашением возвращает 409. Использованное, отменённое или чужое приглашение при попытке принятия возвращает 404. Администратор не может выдать право самому себе. Отзыв членства сохраняет доступ владельца. Все изменения требуют сессию и заголовок `X-CSRF-Token`. Политика находится в `internal/acl`, а все операции с проектами доступны через общий сервис в `internal/projects`.

Полная схема для пустой PostgreSQL находится в [`00001_schema.sql`](internal/database/migrations/00001_schema.sql). Goose применяет этот же файл при первом запуске, а sqlc использует его для генерации Go-обёрток. Запросы хранятся в `internal/database/query`. Для регенерации Go-обёрток используйте `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0 generate`.
