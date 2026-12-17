-- name: ListPublicationOptions :many
SELECT p.id AS page_id, p.title, p.revision, v.id AS version_id,
    COALESCE(v.filename, '')::text AS filename,
    COALESCE(v.version_number, 0)::bigint AS version_number,
    COALESCE(v.size_bytes, 0)::bigint AS size_bytes
FROM pages p
LEFT JOIN (page_artifacts a JOIN artifacts f ON
    (f.project_id, f.id) = (a.project_id, a.artifact_id) AND f.deleted_at IS NULL) ON (a.project_id, a.page_id) = (p.project_id, p.id)
LEFT JOIN artifact_versions v ON (v.project_id, v.artifact_id) = (a.project_id, a.artifact_id)
WHERE p.project_id = $1
ORDER BY p.title, p.id, a.attached_at DESC, a.artifact_id, v.version_number DESC;

-- name: CreatePublication :one
INSERT INTO project_publications (project_id, title, published_by)
SELECT p.id, p.name, sqlc.arg(published_by)
FROM projects p WHERE p.id = sqlc.arg(project_id)
RETURNING id, title, published_at;

-- name: SnapshotPublicationPages :many
WITH selected AS (
    SELECT * FROM ROWS FROM (unnest(sqlc.arg(page_ids)::uuid[]), unnest(sqlc.arg(revisions)::bigint[]))
        WITH ORDINALITY AS input(page_id, revision, position)
),
existing AS (
    SELECT p.id, p.project_id, p.revision, p.title, p.content
    FROM selected s
    JOIN pages p ON p.id = s.page_id
    WHERE p.project_id = sqlc.arg(project_id)
),
captured AS (
    INSERT INTO publication_pages (project_id, publication_id, source_page_id, source_revision, title, content)
    SELECT p.project_id, sqlc.arg(publication_id), p.id, p.revision, p.title, p.content
    FROM existing p JOIN selected s ON (p.id, p.revision) = (s.page_id, s.revision)
    RETURNING source_page_id
)
SELECT CASE
    WHEN p.id IS NULL THEN 'missing'
    WHEN c.source_page_id IS NULL THEN 'stale'
    ELSE 'captured'
END::text AS status
FROM selected s
LEFT JOIN existing p ON p.id = s.page_id
LEFT JOIN captured c ON c.source_page_id = s.page_id
ORDER BY s.position;

-- name: SnapshotPublicationFiles :execrows
WITH selected AS (
    SELECT * FROM ROWS FROM (unnest(sqlc.arg(source_page_ids)::uuid[]), unnest(sqlc.arg(version_ids)::uuid[]))
        AS input(page_id, version_id)
)
INSERT INTO publication_files (project_id, publication_id, page_id, version_id)
SELECT pp.project_id, pp.publication_id, pp.id, v.id
FROM selected s
JOIN publication_pages pp ON pp.source_page_id = s.page_id
JOIN artifact_versions v ON (v.project_id, v.id) = (pp.project_id, s.version_id)
JOIN artifacts f ON (f.project_id, f.id) = (v.project_id, v.artifact_id) AND f.deleted_at IS NULL
JOIN page_artifacts a ON (a.project_id, a.artifact_id, a.page_id) = (v.project_id, v.artifact_id, s.page_id)
WHERE pp.project_id = sqlc.arg(project_id) AND pp.publication_id = sqlc.arg(publication_id);

-- name: ListPublications :many
SELECT id, title, published_at
FROM active_publications
WHERE sqlc.narg(before_id)::uuid IS NULL OR id < sqlc.narg(before_id)
ORDER BY id DESC
LIMIT sqlc.arg(page_limit);

-- name: GetPublication :one
SELECT id, title, published_at
FROM active_publications
WHERE id = $1;

-- name: ListPublishedPages :many
SELECT id, title, content
FROM publication_pages
WHERE publication_id = $1
ORDER BY title, id;

-- name: ListPublishedFiles :many
SELECT f.page_id, v.id AS version_id, v.filename, v.version_number, v.size_bytes
FROM publication_files f
JOIN artifact_versions v ON (v.project_id, v.id) = (f.project_id, f.version_id)
WHERE f.publication_id = $1
ORDER BY v.filename, v.artifact_id, v.version_number DESC;

-- name: GetPublishedFile :one
SELECT v.id AS version_id, v.filename, v.size_bytes, v.object_key, s.backend_key
FROM publication_files f
JOIN artifact_versions v ON (v.project_id, v.id) = (f.project_id, f.version_id)
JOIN project_storage_connections s ON (s.project_id, s.id) = (v.project_id, v.storage_id)
JOIN active_publications p ON (p.project_id, p.id) = (f.project_id, f.publication_id)
WHERE f.publication_id = sqlc.arg(publication_id)
    AND f.page_id = sqlc.arg(page_id) AND f.version_id = sqlc.arg(version_id);

-- name: ListProjectPublications :many
SELECT id, title, published_at, revoked_at
FROM project_publications
WHERE project_id = sqlc.arg(project_id)
    AND (sqlc.narg(before_id)::uuid IS NULL OR id < sqlc.narg(before_id))
ORDER BY id DESC
LIMIT sqlc.arg(page_limit);

-- name: RevokePublication :one
WITH revoked AS (
    UPDATE project_publications p
    SET revoked_at = statement_timestamp()
    WHERE p.project_id = sqlc.arg(project_id) AND p.id = sqlc.arg(publication_id) AND p.revoked_at IS NULL
    RETURNING p.id
)
SELECT EXISTS (SELECT 1 FROM revoked) AS changed, EXISTS (
    SELECT 1
    FROM project_publications p
    WHERE p.project_id = sqlc.arg(project_id) AND p.id = sqlc.arg(publication_id)
) AS found;
