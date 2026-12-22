-- name: GuestLinkPage :one
SELECT title, content, revision FROM pages WHERE project_id = $1 AND id = $2;

-- name: GuestLinkOptions :many
SELECT v.id, v.filename, v.size_bytes, v.version_number
FROM page_artifacts pa
JOIN artifacts a ON (a.project_id,a.id) = (pa.project_id,pa.artifact_id)
JOIN LATERAL (
    SELECT av.id, av.filename, av.size_bytes, av.version_number
    FROM artifact_versions av
    WHERE (av.project_id,av.artifact_id) = (pa.project_id,pa.artifact_id)
    ORDER BY av.version_number DESC LIMIT 1
) v ON true
WHERE pa.project_id = $1 AND pa.page_id = $2 AND a.deleted_at IS NULL
ORDER BY v.filename, v.id;

-- name: FindGuestLinkRequest :one
SELECT id FROM guest_links WHERE project_id = $1 AND created_by = $2 AND request_id = $3;

-- name: CreateGuestLink :one
INSERT INTO guest_links(project_id,page_id,source_revision,title,content,created_by,request_id,secret_hash,expires_at)
SELECT p.project_id, p.id, p.revision, p.title, p.content, sqlc.arg(created_by), sqlc.arg(request_id),
       sqlc.arg(secret_hash), statement_timestamp() + sqlc.arg(ttl_days)::int * interval '24 hours'
FROM pages p WHERE p.project_id = sqlc.arg(project_id) AND p.id = sqlc.arg(page_id) AND p.revision = sqlc.arg(revision)
RETURNING id, expires_at;

-- name: CaptureGuestFiles :one
WITH selected AS (
    SELECT v.artifact_id, v.version_number, NOT EXISTS (
        SELECT FROM artifact_versions newer
        WHERE (newer.project_id,newer.artifact_id) = (v.project_id,v.artifact_id)
          AND newer.version_number > v.version_number
    ) AS current_version
    FROM artifact_versions v
    JOIN artifacts a ON (a.project_id,a.id) = (v.project_id,v.artifact_id)
    JOIN page_artifacts pa ON (pa.project_id,pa.artifact_id) = (v.project_id,v.artifact_id)
    WHERE v.project_id = sqlc.arg(project_id) AND pa.page_id = sqlc.arg(page_id)
      AND v.id = ANY(sqlc.arg(version_ids)::uuid[]) AND a.deleted_at IS NULL
), captured AS (
    INSERT INTO guest_link_files(project_id,link_id,page_id,artifact_id,version_number)
    SELECT sqlc.arg(project_id), sqlc.arg(link_id), sqlc.arg(page_id), artifact_id, version_number
    FROM selected WHERE current_version
    RETURNING artifact_id
)
SELECT (SELECT count(*) FROM selected)::bigint AS matched, (SELECT count(*) FROM captured)::bigint AS inserted;

-- name: RevokeGuestLink :one
WITH revoked AS (
    UPDATE guest_links g SET revoked_at = statement_timestamp()
    WHERE g.project_id = sqlc.arg(project_id) AND g.id = sqlc.arg(link_id)
      AND g.revoked_at IS NULL AND g.expires_at > statement_timestamp()
    RETURNING id
)
SELECT EXISTS (SELECT FROM guest_links g WHERE g.project_id = sqlc.arg(project_id) AND g.id = sqlc.arg(link_id)) AS found;

-- name: ListGuestLinks :many
SELECT id, title, source_revision, created_at, expires_at, revoked_at,
    CASE WHEN revoked_at IS NOT NULL THEN 'revoked'
         WHEN expires_at <= statement_timestamp() THEN 'expired' ELSE 'active' END::text AS status
FROM guest_links
WHERE project_id = sqlc.arg(project_id) AND (sqlc.narg(before_id)::uuid IS NULL OR id < sqlc.narg(before_id))
ORDER BY id DESC LIMIT sqlc.arg(page_limit);

-- name: GuestLinkAccess :one
SELECT id, project_id, page_id, expires_at, revoked_at, statement_timestamp()::timestamptz AS checked_at
FROM guest_links WHERE secret_hash = $1;

-- name: GuestLinkSnapshot :one
SELECT title, content FROM guest_links WHERE project_id = $1 AND id = $2 AND page_id = $3;

-- The owner can see which grants lost a file after deletion. Never use this
-- query to build guest responses.
-- name: ListManagedGuestFiles :many
SELECT f.link_id, v.filename, v.version_number, (a.deleted_at IS NOT NULL)::boolean AS deleted
FROM guest_link_files f
JOIN artifact_versions v ON (v.project_id,v.artifact_id,v.version_number) = (f.project_id,f.artifact_id,f.version_number)
JOIN artifacts a ON (a.project_id,a.id) = (f.project_id,f.artifact_id)
WHERE f.project_id = sqlc.arg(project_id) AND f.link_id = ANY(sqlc.arg(link_ids)::uuid[])
ORDER BY v.filename, v.id;

-- name: ListGuestFiles :many
SELECT v.id, v.filename, v.version_number, v.size_bytes
FROM guest_link_files f
JOIN artifact_versions v ON (v.project_id,v.artifact_id,v.version_number) = (f.project_id,f.artifact_id,f.version_number)
JOIN artifacts a ON (a.project_id,a.id) = (f.project_id,f.artifact_id)
WHERE f.project_id = sqlc.arg(project_id) AND f.link_id = sqlc.arg(link_id) AND f.page_id = sqlc.arg(page_id)
  AND a.deleted_at IS NULL
ORDER BY v.filename, v.id;

-- name: GuestFileLocation :one
SELECT v.id, v.filename, v.version_number, v.size_bytes, v.object_key, s.backend_key
FROM guest_link_files f
JOIN artifact_versions v ON (v.project_id,v.artifact_id,v.version_number) = (f.project_id,f.artifact_id,f.version_number)
JOIN artifacts a ON (a.project_id,a.id) = (f.project_id,f.artifact_id)
JOIN project_storage_connections s ON (s.project_id,s.id) = (v.project_id,v.storage_id)
WHERE f.project_id = sqlc.arg(project_id) AND f.link_id = sqlc.arg(link_id) AND f.page_id = sqlc.arg(page_id)
  AND v.id = sqlc.arg(version_id) AND a.deleted_at IS NULL;
