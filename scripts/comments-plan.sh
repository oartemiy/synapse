#!/usr/bin/env bash
# PostgreSQL 18, disposable database. Run from the repository root after sqlc generate.
set -euo pipefail
: "${SYNAPSE_TEST_DATABASE_URL:?Set the URL of an isolated test database}"
sqlc_query() {
  local query
  query=$(sed -n "/^const $1 = /,/^\`$/p" internal/database/sqlc/comments.sql.go | sed '1d;$d')
  test -n "$query"
  printf '%s;\n' "$query"
}
{
  echo 'BEGIN; CREATE SCHEMA synapse_comment_bench; SET LOCAL search_path = synapse_comment_bench;'
  for migration in internal/database/migrations/*.sql; do
    sed '/^-- +goose Down/,$d' "$migration"
  done
  cat <<'SQL'
INSERT INTO users(username,password_hash) VALUES ('owner','test') RETURNING id AS owner \gset
INSERT INTO users(username,password_hash) VALUES ('editor','test') RETURNING id AS editor \gset
INSERT INTO projects(name,owner_id) VALUES ('test',:'owner') RETURNING id AS project \gset
INSERT INTO project_memberships VALUES (:'project',:'editor','editor');
INSERT INTO pages(project_id,title,content) VALUES (:'project','notes','') RETURNING id AS page \gset
INSERT INTO artifacts(project_id) VALUES (:'project') RETURNING id AS file \gset
INSERT INTO project_storage_connections(project_id,backend_key,label,class)
 VALUES (:'project','local','local','hot') RETURNING id AS storage \gset
INSERT INTO artifact_versions(project_id,artifact_id,version_number,storage_id,object_key,filename,size_bytes,sha256,created_by,upload_key,request_fingerprint)
 VALUES (:'project',:'file',1,:'storage','a','a',1,decode(repeat('00',32),'hex'),:'owner',gen_random_uuid(),decode(repeat('00',32),'hex'));
PREPARE page_notes(uuid,uuid,bigint,int) AS
SQL
  sqlc_query listPageComments
  echo 'PREPARE file_notes(uuid,uuid,bigint,int) AS'
  sqlc_query listArtifactComments
  echo 'PREPARE position_of(uuid,uuid,uuid,uuid) AS'
  sqlc_query getCommentPosition
  for size in 0 10 50000; do
    echo "\\echo size=$size"
    if (( size > 0 )); then
      echo "INSERT INTO comments(project_id,page_id,artifact_id,revision,version_number,author_id,body,request_id)
        SELECT :'project',CASE WHEN is_page THEN :'page'::uuid END,CASE WHEN NOT is_page THEN :'file'::uuid END,
        CASE WHEN is_page THEN 1 END,CASE WHEN NOT is_page THEN 1 END,
        CASE WHEN i%2=0 THEN :'editor'::uuid ELSE :'owner'::uuid END,repeat('sample',30),gen_random_uuid()
        FROM generate_series(1,$size - (SELECT count(*) FROM comments WHERE page_id IS NOT NULL)) i
        CROSS JOIN (VALUES(true),(false)) t(is_page);"
    fi
    echo 'ANALYZE comments; ANALYZE users;'
    for target in page file; do
      for upper in 9223372036854775807 10000; do
        if (( size < 50000 && upper == 10000 )); then continue; fi
        echo "\\echo target=$target upper=$upper"
        for run in {1..20}; do
          echo "EXPLAIN (ANALYZE,BUFFERS,TIMING OFF) EXECUTE ${target}_notes(:'project',:'$target',$upper,51);"
        done
      done
    done
  done
  cat <<'SQL'
SELECT id AS anchor FROM comments WHERE page_id=:'page' AND seq<=10000 ORDER BY seq DESC LIMIT 1 \gset
EXPLAIN (ANALYZE,BUFFERS) EXECUTE position_of(:'project',:'anchor',:'page',NULL);
ROLLBACK;
SQL
} | psql -Xq -v ON_ERROR_STOP=1 "$SYNAPSE_TEST_DATABASE_URL"
