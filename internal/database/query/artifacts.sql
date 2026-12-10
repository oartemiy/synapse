-- name: ListStorageConnections :many
SELECT * FROM project_storage_connections
WHERE project_id = $1
ORDER BY is_default DESC, label, id;

-- name: GetStorageConnection :one
SELECT * FROM project_storage_connections
WHERE project_id = sqlc.arg(project_id)
    AND CASE WHEN sqlc.arg(use_default)::boolean THEN is_default ELSE id = sqlc.narg(id)::uuid END;

-- name: GetStorageByBackend :one
SELECT * FROM project_storage_connections WHERE project_id = $1 AND backend_key = $2;

-- name: CreateStorageConnection :one
INSERT INTO project_storage_connections (project_id, backend_key, label, class, is_default)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetUpload :one
SELECT * FROM artifacts
WHERE project_id = $1 AND created_by = $2 AND upload_key = $3;

-- name: CreateArtifact :one
INSERT INTO artifacts (project_id, storage_id, object_key, filename, size_bytes, sha256, created_by, upload_key, request_fingerprint)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: ListArtifacts :many
SELECT * FROM artifacts
WHERE project_id = sqlc.arg(project_id)
    AND (sqlc.narg(before_id)::uuid IS NULL OR (created_at, id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_limit);

-- name: GetArtifactRelationship :one
SELECT sqlc.embed(a), s.backend_key, p.owner_id, COALESCE(m.role, '')::text AS role
FROM artifacts a
JOIN project_storage_connections s ON (s.project_id, s.id) = (a.project_id, a.storage_id)
JOIN projects p ON p.id = a.project_id
LEFT JOIN project_memberships m ON m.project_id = p.id AND m.user_id = sqlc.arg(user_id)
WHERE a.project_id = sqlc.arg(project_id) AND a.id = sqlc.arg(artifact_id)
    AND (p.owner_id = sqlc.arg(user_id) OR m.user_id IS NOT NULL);

-- name: AttachmentTargetsExist :one
SELECT EXISTS (
    SELECT 1 FROM pages p
    JOIN artifacts a ON a.project_id = p.project_id
    WHERE p.project_id = sqlc.arg(project_id) AND p.id = sqlc.arg(page_id) AND a.id = sqlc.arg(artifact_id)
);

-- name: AttachArtifact :exec
INSERT INTO page_artifacts (project_id, page_id, artifact_id)
VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING;

-- name: ListPageArtifacts :many
SELECT sqlc.embed(a), pa.attached_at
FROM page_artifacts pa
JOIN artifacts a ON (a.project_id, a.id) = (pa.project_id, pa.artifact_id)
WHERE pa.project_id = sqlc.arg(project_id) AND pa.page_id = sqlc.arg(page_id)
    AND (sqlc.narg(before_id)::uuid IS NULL OR (pa.attached_at, pa.artifact_id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY pa.attached_at DESC, pa.artifact_id DESC
LIMIT sqlc.arg(page_limit);

-- name: ListStoredObjectKeys :many
SELECT a.object_key
FROM artifacts a
JOIN project_storage_connections s ON (s.project_id, s.id) = (a.project_id, a.storage_id)
WHERE s.backend_key = $1
ORDER BY a.object_key;
