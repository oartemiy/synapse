#!/usr/bin/env bash
# Run from the repository root on a disposable PostgreSQL 18 database.
# All synthetic data, including the schema, disappears on rollback or disconnect.
set -euo pipefail
: "${SYNAPSE_TEST_DATABASE_URL:?Set the URL of an isolated test database}"

# Use sqlc's positional parameters, so we measure the same statement as the service.
query=$(sed -n '/^const listProjectEvents = /,/^`$/p' internal/database/sqlc/activity.sql.go | sed '1d;$d')
test -n "$query"

{
  echo 'BEGIN; CREATE SCHEMA synapse_activity_bench; SET LOCAL search_path = synapse_activity_bench;'
  for migration in internal/database/migrations/*.sql; do
    sed '/^-- +goose Down/,$d' "$migration"
  done
  cat <<'SQL'
INSERT INTO users(username,password_hash) values ('owner','test') returning id as owner \gset
INSERT INTO users(username,password_hash) values ('reader','test') returning id as reader \gset
INSERT INTO projects(name,owner_id) values ('test',:'owner') returning id as project \gset
INSERT INTO project_memberships values (:'project',:'reader','viewer');
INSERT INTO artifacts(project_id,display_name) SELECT :'project',i::text FROM generate_series(1,1000) i;
INSERT INTO project_events(project_id,kind,actor_id,artifact_id)
SELECT :'project','artifact.details_updated',:'owner',a.id FROM generate_series(1,10000) i JOIN artifacts a ON a.display_name::int=i%1000+1 ORDER BY i;
ANALYZE project_events;
ANALYZE artifacts;
PREPARE feed(uuid,uuid,bigint,int) AS
SQL
  printf '%s;\n' "$query"
  cat <<'SQL'
EXPLAIN(ANALYZE,BUFFERS) EXECUTE feed(:'reader',:'project',9223372036854775807,51);
INSERT INTO project_events(project_id,kind,actor_id,artifact_id)
SELECT :'project','artifact.details_updated',:'owner',a.id FROM generate_series(1,990000) i JOIN artifacts a ON a.display_name::int=i%1000+1 ORDER BY i;
ANALYZE project_events;
SQL
  for denied in 0 900 990 1000; do
    echo "INSERT INTO artifact_permissions SELECT project_id,id,:'reader','deny'
      FROM artifacts WHERE display_name::int <= $denied ON CONFLICT DO NOTHING;
      ANALYZE artifact_permissions;"
    for upper in 9223372036854775807 500001; do
      printf '\\echo denied=%s upper=%s\n' "$denied" "$upper"
      for run in {1..20}; do
        echo "EXPLAIN (ANALYZE, BUFFERS, TIMING OFF) EXECUTE feed(:'reader',:'project',$upper,51);"
      done
    done
  done
  echo "EXPLAIN (ANALYZE, BUFFERS) EXECUTE feed(:'owner',:'project',9223372036854775807,51); ROLLBACK;"
} | psql -Xq -v ON_ERROR_STOP=1 "$SYNAPSE_TEST_DATABASE_URL"
