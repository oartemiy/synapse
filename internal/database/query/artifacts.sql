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
SELECT sqlc.embed(v), sqlc.embed(a)
FROM artifact_versions v
JOIN artifacts a ON (a.project_id, a.id) = (v.project_id, v.artifact_id)
WHERE v.project_id = $1 AND v.created_by = $2 AND v.upload_key = $3;

-- name: CreateArtifact :one
INSERT INTO artifacts (project_id) VALUES ($1)
RETURNING *;

-- name: CreateArtifactVersion :one
WITH version AS (
    INSERT INTO artifact_versions (
        project_id, artifact_id, version_number, storage_id, object_key, filename,
        size_bytes, sha256, created_by, upload_key, request_fingerprint
    )
    SELECT a.project_id, a.id, COALESCE((
        SELECT max(v.version_number) FROM artifact_versions v
        WHERE (v.project_id, v.artifact_id) = (a.project_id, a.id)
    ), 0) + 1, sqlc.arg(storage_id), sqlc.arg(object_key), sqlc.arg(filename),
        sqlc.arg(size_bytes), sqlc.arg(sha256), sqlc.arg(created_by), sqlc.arg(upload_key), sqlc.arg(request_fingerprint)
    FROM artifacts a
    WHERE a.project_id = sqlc.arg(project_id) AND a.id = sqlc.arg(artifact_id) AND a.deleted_at IS NULL
    RETURNING *
)
SELECT sqlc.embed(v), sqlc.embed(a)
FROM version v
JOIN artifacts a ON (a.project_id, a.id) = (v.project_id, v.artifact_id);

-- name: ListArtifacts :many
SELECT sqlc.embed(v), sqlc.embed(a), COALESCE(ap.access, 'inherit')::text AS permission
FROM artifacts a
LEFT JOIN artifact_permissions ap ON (ap.project_id, ap.artifact_id, ap.user_id) = (a.project_id, a.id, sqlc.arg(user_id))
JOIN LATERAL (
    SELECT v.* FROM artifact_versions v
    WHERE (v.project_id, v.artifact_id) = (a.project_id, a.id)
    ORDER BY v.version_number DESC LIMIT 1
) v ON true
WHERE a.project_id = sqlc.arg(project_id)
    AND a.deleted_at IS NULL
    AND ap.access IS DISTINCT FROM 'deny'
    AND (sqlc.narg(before_id)::uuid IS NULL OR (a.created_at, a.id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg(page_limit);

-- name: GetArtifactRelationship :one
SELECT sqlc.embed(v), sqlc.embed(a), COALESCE(ap.access, 'inherit')::text AS permission, s.backend_key, p.owner_id, COALESCE(m.role, '')::text AS role
FROM artifacts a
LEFT JOIN artifact_permissions ap ON (ap.project_id, ap.artifact_id, ap.user_id) = (a.project_id, a.id, sqlc.arg(user_id))
JOIN LATERAL (
    SELECT v.* FROM artifact_versions v
    WHERE (v.project_id, v.artifact_id) = (a.project_id, a.id)
       AND (sqlc.narg(version_id)::uuid IS NULL OR v.id = sqlc.narg(version_id))
    ORDER BY v.version_number DESC LIMIT 1
) v ON true
JOIN project_storage_connections s ON (s.project_id, s.id) = (v.project_id, v.storage_id)
JOIN projects p ON p.id = a.project_id
LEFT JOIN project_memberships m ON m.project_id = p.id AND m.user_id = sqlc.arg(user_id)
WHERE a.project_id = sqlc.arg(project_id) AND a.id = sqlc.arg(artifact_id) AND a.deleted_at IS NULL
    AND (p.owner_id = sqlc.arg(user_id) OR m.user_id IS NOT NULL);

-- name: ListArtifactVersions :many
SELECT sqlc.embed(v), sqlc.embed(a)
FROM artifact_versions v
JOIN artifacts a ON (a.project_id, a.id) = (v.project_id, v.artifact_id)
WHERE v.project_id = sqlc.arg(project_id) AND v.artifact_id = sqlc.arg(artifact_id)
    AND a.deleted_at IS NULL
    AND (sqlc.narg(before_version)::bigint IS NULL OR v.version_number < sqlc.narg(before_version))
ORDER BY v.version_number DESC
LIMIT sqlc.arg(page_limit);

-- name: AttachArtifact :exec
INSERT INTO page_artifacts (project_id, page_id, artifact_id)
VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING;

-- name: ListPageArtifacts :many
SELECT sqlc.embed(v), sqlc.embed(a), COALESCE(ap.access, 'inherit')::text AS permission, pa.attached_at
FROM page_artifacts pa
JOIN artifacts a ON (a.project_id, a.id) = (pa.project_id, pa.artifact_id)
LEFT JOIN artifact_permissions ap ON (ap.project_id, ap.artifact_id, ap.user_id) = (a.project_id, a.id, sqlc.arg(user_id))
JOIN LATERAL (
    SELECT v.* FROM artifact_versions v
    WHERE (v.project_id, v.artifact_id) = (a.project_id, a.id)
    ORDER BY v.version_number DESC LIMIT 1
) v ON true
WHERE pa.project_id = sqlc.arg(project_id) AND pa.page_id = sqlc.arg(page_id)
    AND a.deleted_at IS NULL
    AND ap.access IS DISTINCT FROM 'deny'
    AND (sqlc.narg(before_id)::uuid IS NULL OR (pa.attached_at, pa.artifact_id) < (sqlc.narg(before_time)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY pa.attached_at DESC, pa.artifact_id DESC
LIMIT sqlc.arg(page_limit);

-- name: ListStoredObjectKeys :many
SELECT v.object_key
FROM artifact_versions v
JOIN project_storage_connections s ON (s.project_id, s.id) = (v.project_id, v.storage_id)
WHERE s.backend_key = $1
ORDER BY v.object_key;

-- name: MoveArtifact :execrows
UPDATE artifact_versions v
SET storage_id = sqlc.arg(destination), object_key = sqlc.arg(destination_key)
WHERE v.project_id = sqlc.arg(project_id) AND v.artifact_id = sqlc.arg(artifact_id)
    AND v.id = sqlc.arg(version_id) AND v.storage_id = sqlc.arg(source) AND v.object_key = sqlc.arg(source_key)
    AND EXISTS (SELECT 1 FROM artifacts a WHERE (a.project_id, a.id) = (v.project_id, v.artifact_id) AND a.deleted_at IS NULL)
    AND NOT EXISTS (
        SELECT 1 FROM artifact_versions newer
        WHERE (newer.project_id, newer.artifact_id) = (v.project_id, v.artifact_id)
            AND newer.version_number > v.version_number
    );

-- name: ListArtifactPermissions :many
SELECT m.user_id, u.username, m.role, COALESCE(ap.access, 'inherit')::text AS permission
FROM project_memberships m JOIN users u ON u.id = m.user_id
LEFT JOIN artifact_permissions ap
    ON (ap.project_id, ap.user_id, ap.artifact_id) = (m.project_id, m.user_id, sqlc.arg(artifact_id))
WHERE m.project_id = sqlc.arg(project_id)
ORDER BY u.username;

-- name: GetMemberFileRule :one
SELECT m.role, COALESCE(ap.access, 'inherit')::text AS permission
FROM project_memberships m
LEFT JOIN artifact_permissions ap ON (ap.project_id, ap.user_id, ap.artifact_id)
    = (m.project_id, m.user_id, sqlc.arg(artifact_id))
WHERE m.project_id = sqlc.arg(project_id) AND m.user_id = sqlc.arg(user_id);

-- name: MarkArtifactDeleted :execrows
UPDATE artifacts SET deleted_at = statement_timestamp()
WHERE project_id = $1 AND id = $2 AND deleted_at IS NULL;

-- name: SetArtifactPermission :execrows
INSERT INTO artifact_permissions (project_id, artifact_id, user_id, access)
VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id, artifact_id, user_id) DO UPDATE SET access = excluded.access
WHERE artifact_permissions.access IS DISTINCT FROM excluded.access;

-- name: ResetArtifactPermission :execrows
DELETE FROM artifact_permissions WHERE project_id = $1 AND artifact_id = $2 AND user_id = $3;

-- name: UpdateArtifactDetails :execrows
UPDATE artifacts SET display_name = $3, description = $4
WHERE project_id = $1 AND id = $2 AND deleted_at IS NULL;
