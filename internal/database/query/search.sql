-- name: SearchPages :many
SELECT p.id, p.title,
    substr(p.content, greatest(1, strpos(lower(p.content COLLATE pg_unicode_fast),
        lower(sqlc.arg(needle)::text COLLATE pg_unicode_fast)) - 40), 200)::text AS snippet
FROM pages p
WHERE p.project_id = sqlc.arg(project_id)
    AND (sqlc.narg(before_id)::uuid IS NULL OR p.id < sqlc.narg(before_id)::uuid)
    AND (lower(p.title COLLATE pg_unicode_fast) LIKE lower(sqlc.arg(pattern)::text COLLATE pg_unicode_fast)
      OR lower(p.content COLLATE pg_unicode_fast) LIKE lower(sqlc.arg(pattern)::text COLLATE pg_unicode_fast))
ORDER BY p.id DESC
LIMIT sqlc.arg(page_limit);

-- name: SearchArtifacts :many
-- Only the latest version can match by filename. UNION deduplicates a match in both fields.
WITH matches AS (
    SELECT a.id AS artifact_id FROM artifacts a
    WHERE a.project_id = sqlc.arg(project_id) AND a.deleted_at IS NULL
      AND lower(a.display_name COLLATE pg_unicode_fast) LIKE lower(sqlc.arg(pattern)::text COLLATE pg_unicode_fast)
    UNION
    SELECT v.artifact_id FROM artifact_versions v
    WHERE v.project_id = sqlc.arg(project_id)
      AND lower(v.filename COLLATE pg_unicode_fast) LIKE lower(sqlc.arg(pattern)::text COLLATE pg_unicode_fast)
      AND NOT EXISTS (
          SELECT FROM artifact_versions newer
          WHERE (newer.project_id, newer.artifact_id) = (v.project_id, v.artifact_id)
            AND newer.version_number > v.version_number
      )
)
SELECT a.id, a.display_name, latest.filename, COALESCE(ap.access,'inherit')::text AS permission
FROM matches m
JOIN artifacts a ON a.project_id = sqlc.arg(project_id) AND a.id = m.artifact_id
LEFT JOIN artifact_permissions ap ON (ap.project_id, ap.artifact_id, ap.user_id) = (a.project_id, a.id, sqlc.arg(user_id))
JOIN LATERAL (
    SELECT av.filename FROM artifact_versions av
    WHERE (av.project_id,av.artifact_id) = (a.project_id,a.id)
    ORDER BY av.version_number DESC LIMIT 1
) latest ON true
WHERE a.deleted_at IS NULL AND ap.access IS DISTINCT FROM 'deny'
    AND (sqlc.narg(before_id)::uuid IS NULL OR a.id < sqlc.narg(before_id)::uuid)
ORDER BY a.id DESC
LIMIT sqlc.arg(page_limit);
