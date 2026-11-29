# Synapse

Портал научной группы. В первом сценарии администратор создаёт участников, а Synapse выполняет вход в JupyterHub по OpenID Connect.

## Локальный запуск

Требуется Docker с Compose v2. Команды выполняются из корня репозитория.

```sh
(
  umask 077
  printf 'POSTGRES_PASSWORD=%s\nJUPYTERHUB_CLIENT_SECRET=%s\n' \
    "$(openssl rand -hex 32)" "$(openssl rand -hex 32)" > deployments/.env
)
docker compose --env-file deployments/.env -f deployments/compose.yaml up --build -d
docker compose --env-file deployments/.env -f deployments/compose.yaml exec portal synapse create-admin admin
```

Сгенерируйте `deployments/.env` один раз. Docker Compose хранит PostgreSQL и состояние JupyterHub в именованных томах. Миграции goose применяются при запуске портала и перед `create-admin`. Пароль администратора вводится дважды в интерактивном терминале без эха. Используйте пароль длиной от 12 до 128 байт.

1. Откройте [портал](http://portal.localhost:8080/) и войдите как `admin`.
2. В форме **Create member** задайте имя и пароль участника. Имя начинается со строчной латинской буквы и содержит от 3 до 32 строчных латинских букв, цифр или знаков подчёркивания.
3. Откройте отдельный профиль браузера или приватное окно и войдите в портал как участник.
4. Нажмите **Open JupyterHub**. Откроется [Hub Home](http://hub.localhost:8000/hub/home). Hub использует имя `u_<sub>`, где `sub` совпадает с **Account ID** на странице портала. Повторный ввод пароля не требуется.
5. Для второго участника создайте ещё одну учётную запись и откройте другой независимый профиль браузера.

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
  -e POSTGRES_USER=synapse -e POSTGRES_PASSWORD=test-only postgres:16-bookworm
until docker exec synapse-test-db pg_isready -U synapse; do sleep 1; done
SYNAPSE_TEST_DATABASE_URL='postgres://synapse:test-only@127.0.0.1:55432/synapse?sslmode=disable' make test
docker stop synapse-test-db
```

Каждый тест создаёт собственную схему. Проверяются 401 и 403, ротация сессии, CSRF, точный redirect URI, PKCE S256, истечение и однократное потребление кода при параллельном обмене, подпись и nonce ID token, userinfo, сохранение ключа и пользователя, отзыв сессии и токена после выхода. Для проектов проверяются персональные списки, ограничения администратора, выдача и отзыв доступа, а также сохранение прав владельца. Без `SYNAPSE_TEST_DATABASE_URL` PostgreSQL-тест пропускается.

### Chromium и JupyterHub

С запущенным стендом и созданным администратором запустите в Bash. Тестовые участники получают случайные имена и остаются в базе до удаления тестового тома.

```bash
browser_deps="$(mktemp -d)"
npm install --prefix "$browser_deps" playwright@1.56.1
"$browser_deps/node_modules/.bin/playwright" install chromium
read -rsp 'Пароль администратора Synapse: ' SYNAPSE_DEMO_ADMIN_PASSWORD
printf '\n'
NODE_PATH="$browser_deps/node_modules" \
  SYNAPSE_DEMO_ADMIN_PASSWORD="$SYNAPSE_DEMO_ADMIN_PASSWORD" \
  node scripts/browser-check.cjs
unset SYNAPSE_DEMO_ADMIN_PASSWORD
```

При установленном Chrome можно задать `SYNAPSE_BROWSER_CHANNEL=chrome` вместо установки Chromium. Для другого имени администратора задайте `SYNAPSE_DEMO_ADMIN`.

## Конфигурация и API

| Переменная | Назначение |
| --- | --- |
| `DATABASE_URL` | Строка подключения PostgreSQL |
| `SYNAPSE_LISTEN` | Адрес HTTP-сервера, по умолчанию `:8080` |
| `SYNAPSE_ISSUER` | Канонический origin портала. Для HTTPS сохраняйте исходный Host при проксировании |
| `SYNAPSE_SESSION_TTL` | Срок сессии, по умолчанию `8h` |
| `SYNAPSE_HUB_URL` | Ссылка на Hub |
| `SYNAPSE_HUB_LOGOUT_URL` | Адрес выхода из Hub, опционально |
| `SYNAPSE_OIDC_CLIENTS` | JSON-массив объектов с `id`, `redirect_uris` и опциональным `secret_env` |

Для регистрации клиента добавьте запись в массив. Для конфиденциального клиента `secret_env` указывает имя переменной с секретом. Для публичного клиента опустите `secret_env` и используйте PKCE S256. HTTPS включает `Secure` и префикс `__Host-` для cookie портала. Discovery доступен на `/.well-known/openid-configuration`, JWKS на `/keys`. Клиент Hub использует state из подписанной cookie, проверяет подпись, issuer, audience и nonce ID token и сравнивает `sub` с UserInfo.

`GET /api/me` возвращает текущий профиль. `POST /api/users` принимает JSON с полями `username` и `password`, требует сессию администратора и заголовок `X-CSRF-Token` со значением скрытого поля `csrf` со страницы профиля. Разрешения проверяются в `internal/acl` по идентификатору пользователя и роли из PostgreSQL. Будущий MCP сможет использовать этот ACL после проверки собственного access token с отдельными audience и scopes.

### Проекты и членство

Любой вошедший пользователь может создать проект. Создатель становится владельцем и сразу видит проект в своём списке. Список включает также проекты, к которым пользователю выдали право чтения. Роль администратора портала сама по себе не даёт права читать чужой проект.

| Запрос | Результат |
| --- | --- |
| `POST /api/projects` с телом `{"name":"Название проекта"}` | Создаёт проект для текущего пользователя и возвращает его с кодом 201 |
| `GET /api/projects` | Возвращает массив доступных проектов |
| `GET /api/projects/{project}` | Возвращает проект или 404, если проект отсутствует либо недоступен |
| `PUT /api/projects/{project}/members/{user}` с телом `{"permission":"read"}` | Администратор выдаёт пользователю право чтения, ответ 204 |
| `DELETE /api/projects/{project}/members/{user}` | Администратор отзывает выданное право, ответ 204, включая повторный запрос |

`{project}` — идентификатор из ответа на создание, `{user}` — Account ID пользователя. Администратор может управлять доступом по известному идентификатору проекта, даже если сам не может его открыть. Администратор не может выдать право самому себе. Отзыв членства сохраняет доступ владельца. Все изменения требуют сессию и заголовок `X-CSRF-Token`. Политика находится в `internal/acl`, а все операции с проектами доступны через общий сервис в `internal/projects`.

Запросы хранятся в `internal/database/query`, миграции в `internal/database/migrations`. Для регенерации Go-обёрток используйте `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0 generate`.
