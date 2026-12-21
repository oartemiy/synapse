# ФТ-07. Проверка поиска 21 декабря 2026 года

Ветка feat/project-artifacts, базовый коммит 799a9ab с локальным ФТ-06. Основная рабочая копия проверена с Go 1.27.5 и отдельной PostgreSQL 18.7. Браузерные сценарии выполнялись в Chrome через Playwright 1.56.1 на отдельном Compose-проекте с PostgreSQL 18, локальным томом и MinIO. Пользовательские данные не обновлялись.

## Изменения

| Область | Пути относительно корня |
|---|---|
| Проектирование и инструкция | SYNAPSE_FT07_DESIGN.md, README.md, docs/ft07-checks.md |
| БД | internal/database/migrations/00005_project_search.sql, internal/database/query/search.sql, internal/database/sqlc/search.sql.go |
| Прикладной сервис и адаптер | internal/projects/search.go, internal/projects/repository.go, internal/projects/postgres/postgres_search.go |
| REST и веб | internal/portal/routes.go, internal/portal/search.go, internal/portal/templates/search.html |
| Проверки | internal/database/user_identity_test.go, internal/portal/account_migration_test.go, internal/portal/search_test.go, scripts/search-browser-check.cjs, scripts/search-plan.sh |

Существующие локальные изменения ФТ-06 сохранены. Для ФТ-07 не нужны изменения в OIDC, MCP, хранилищах или Compose.

## Проверенные сценарии

| Требование | Результат |
|---|---|
| § 8.3, заголовок | «методик» нашёл «Методика опыта». Переход открыл нужную страницу |
| § 8.3, текст | «РОГ СРАБ» нашёл «Порог срабатывания». HTML из текста отобразился как текст |
| § 8.3, имя файла | «НЫЕ.CSV» нашёл «данные.csv» при отображаемом названии «Таблица опыта». Переход открыл историю файла |
| ФТ-07, название | «таблиц» нашёл тот же файл. Совпадения по двум полям не создают дублей |
| ФТ-05 и ФТ-07 | Запрет убрал файл до LIMIT. Для «опыта» с limit=1 исчезла ссылка продолжения, старая порция пуста. Прямое скачивание вернуло 404. Владельцу и редактору файл остался виден. Возврат view восстановил доступ. После исключения прежняя сессия давала 404 для REST и веб-поиска и 200 для /api/me |
| Дополнительные проверки | Закрытый проект, непринятое приглашение, отсутствие сессии, точные %, _ и обратная косая черта, старая версия, переименование, удаление, чужой проект, ограничение длины фрагмента, неверные параметры и смена групп при пагинации |
| ФТ-06 | Проверены права, комментарии к странице и файлу v2, сохранение контекста после v3, две привязки, перезапуск, приватность снимка и закрытие обсуждения после удаления |
| ФТ-08 | Пройдены семь локальных событий, прежние курсоры, удаление файла и отзыв публикации. Реальный push GitLab не проверялся, связанного репозитория и обработчика webhook в этом этапе нет |
| Схема | Чистая установка, обновление заполненной 4 до 5, повторный запуск и откат индексов без потери комментария. Старые 7 и 8 проверены на реконструированных фикстурах, без производственного дампа |

В полном прогоне с детектором гонок прошли 49 тестов верхнего уровня. TestS3BlobStore выполнен отдельно. Линтер сообщил 0 замечаний. В обоих финальных браузерных прогонах поиска во время действия deny перезапускали БД и портал. Дайджесты упорядоченных строк artifact_permissions, comments и project_events совпали, поиск читателя по-прежнему не возвращал закрытый файл.

## Как выполнялись проверки

Подготовка отдельной БД и переменных приведена в [README](../README.md#проверка-фт-07). Для полного прогона GOFLAGS отключает кеш тестов и включает подробный журнал. PostgreSQL-тесты выполнялись с SYNAPSE_TEST_DATABASE_URL. Повторная генерация sqlc оставила контрольные суммы всех сгенерированных файлов без изменений.

```bash
go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0 generate
go test -count=1 -v ./internal/portal -run '^TestProjectSearch$'
GOFLAGS='-count=1 -v' make test
make lint
go vet ./...
git diff --check
bash scripts/search-plan.sh > search-plan.log
bash scripts/comments-plan.sh > comments-plan.log
bash scripts/activity-plan.sh > activity-plan.log
```

Для браузера использованы отдельные SYNAPSE_DEMO_COMPOSE_PROJECT и SYNAPSE_DEMO_ENV_FILE, NODE_PATH, SYNAPSE_BROWSER_CHANNEL=chrome. Сборка portal и запуск зависимостей через compose build portal и up -d --no-build --wait portal с уже собранным образом MinIO. Сценарии изменяют тестовые данные и перезапускают контейнеры.

```bash
for backend in local s3; do
  export SYNAPSE_TEST_STORAGE_BACKEND="$backend"
  node scripts/comments-browser-check.cjs
  node scripts/activity-browser-check.cjs
  SYNAPSE_TEST_FILE_PERMISSIONS=1 node scripts/artifacts-browser-check.cjs
  node scripts/search-browser-check.cjs
done
unset SYNAPSE_TEST_STORAGE_BACKEND
node scripts/pages-browser-check.cjs
```

Отдельно пройден TestS3BlobStore с SYNAPSE_TEST_S3=1 в контейнере portal по инструкции README. В обычном локальном Go-прогоне он пропускается, поскольку MinIO доступен внутри сети Compose.

## Наблюдения по SQL

На каждый прогон scripts/search-plan.sh создавались 30 000 страниц и 30 000 файлов в транзакции с последующим откатом. Использованы запросы sqlc с LIMIT 21. Для каждой выборки десять совпадений, после запрета всех десяти файлов — ноль. Ниже время выполнения одного EXPLAIN (ANALYZE, BUFFERS) в мс. Время проверки сессии, членства, HTTP и рендеринга не включено.

| Поле или фильтр | libc en_US.UTF-8 | libc C |
|---|---:|---:|
| Заголовок | 0,115 | 24,710 |
| Текст | 0,060 | 24,722 |
| Имя файла | 0,169 | 12,160 |
| Название | 0,134 | 12,171 |
| Имя после deny | 0,095 | 12,313 |

В en_US.UTF-8 план использовал GIN по заголовку и тексту, а для файлов по названию и имени версии. В C наблюдались полные проходы по страницам и названиям, при этом результаты совпали. Явный pg_unicode_fast в выражении lower обеспечивает регистр, но сам по себе не гарантирует извлечение триграмм pg_trgm. Аналогичная деградация наблюдалась с провайдером builtin PG_UNICODE_FAST при datctype=C. У Compose-БД datctype=en_US.utf8. Это разовые локальные измерения на избирательных запросах. Нагрузку при конкурентной записи и время поиска широко распространённых подстрок не измеряли.
