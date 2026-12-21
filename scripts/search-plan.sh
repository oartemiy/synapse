#!/usr/bin/env bash
# Run only against a disposable PostgreSQL 18 database.
set -euo pipefail
: "${SYNAPSE_TEST_DATABASE_URL:?Set the URL of an isolated test database}"
pages=$(sed -n '/^const searchPages = /,/^`$/p' internal/database/sqlc/search.sql.go | sed '1d;$d')
files=$(sed -n '/^const searchArtifacts = /,/^`$/p' internal/database/sqlc/search.sql.go | sed '1d;$d')
test -n "$pages" && test -n "$files" || exit 1
{
  echo 'BEGIN; CREATE SCHEMA ft07_bench; SET LOCAL search_path = ft07_bench;'
  for migration in internal/database/migrations/0000{1,2,3,4}_*.sql; do
    sed '/^-- +goose Down/,$d' "$migration"
  done
  cat <<'SQL'
SELECT datlocprovider, datcollate, datctype, datlocale FROM pg_database WHERE datname=current_database();
INSERT INTO users(username,password_hash) VALUES ('owner','test') RETURNING id AS owner \gset
INSERT INTO users(username,password_hash) VALUES ('reader','test') RETURNING id AS reader \gset
INSERT INTO projects(name,owner_id) VALUES ('project',:'owner') RETURNING id AS project \gset
INSERT INTO project_memberships VALUES (:'project',:'reader','viewer');
INSERT INTO pages(project_id,title,content)
SELECT :'project',CASE WHEN i%3000=0 THEN 'Методика ' ELSE 'Запись ' END || i,
  repeat(md5(i::text),8) || CASE WHEN i%3000=0 THEN ' Порог срабатывания' ELSE '' END
FROM generate_series(1,30000) i;
INSERT INTO project_storage_connections(project_id,backend_key,label,class)
VALUES (:'project','local','local','hot') RETURNING id AS storage \gset
INSERT INTO artifacts(project_id,display_name)
SELECT :'project',CASE WHEN i%3000=0 THEN 'Прибор ' ELSE 'Таблица ' END || i
FROM generate_series(1,30000) i;
INSERT INTO artifact_versions(project_id,artifact_id,version_number,storage_id,object_key,filename,size_bytes,sha256,created_by,upload_key,request_fingerprint)
SELECT project_id,id,1,:'storage',id::text,
  CASE WHEN display_name LIKE 'Прибор %' THEN 'Замеры_июнь.csv' ELSE 'data.csv' END,
  1,decode(repeat('00',32),'hex'),:'owner',gen_random_uuid(),decode(repeat('00',32),'hex') FROM artifacts;
SQL
  sed '/^-- +goose Down/,$d' internal/database/migrations/00005_project_search.sql
  echo 'ANALYZE pages; ANALYZE artifacts; ANALYZE artifact_versions; ANALYZE artifact_permissions;'
  printf 'PREPARE find_pages(text,uuid,uuid,text,int) AS %s;\n' "$pages"
  printf 'PREPARE find_files(uuid,uuid,uuid,int,text) AS %s;\n' "$files"
  cat <<'SQL'
EXPLAIN (ANALYZE, BUFFERS) EXECUTE find_pages('методик',:'project',NULL,'%методик%',21);
EXPLAIN (ANALYZE, BUFFERS) EXECUTE find_pages('порог сра',:'project',NULL,'%порог сра%',21);
EXPLAIN (ANALYZE, BUFFERS) EXECUTE find_files(:'project',:'reader',NULL,21,'%июнь%');
EXPLAIN (ANALYZE, BUFFERS) EXECUTE find_files(:'project',:'reader',NULL,21,'%прибор%');
INSERT INTO artifact_permissions SELECT project_id,id,:'reader','deny' FROM artifacts WHERE display_name LIKE 'Прибор %';
ANALYZE artifact_permissions;
EXPLAIN (ANALYZE, BUFFERS) EXECUTE find_files(:'project',:'reader',NULL,21,'%июнь%');
ROLLBACK;
SQL
} | psql -Xq -v ON_ERROR_STOP=1 "$SYNAPSE_TEST_DATABASE_URL"
