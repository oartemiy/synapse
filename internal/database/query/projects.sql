-- name: CreateProject :one
INSERT INTO projects (id, name, owner_id)
VALUES ($1, $2, $3)
RETURNING *;

-- name: ListProjectRelationships :many
WITH related AS (
    SELECT id AS project_id FROM projects WHERE owner_id = sqlc.arg(user_id)
    UNION
    SELECT project_id FROM project_memberships WHERE user_id = sqlc.arg(user_id)
)
SELECT sqlc.embed(p), COALESCE(m.permission, '')::text AS permission
FROM related
JOIN projects p ON p.id = related.project_id
LEFT JOIN project_memberships m ON m.project_id = p.id AND m.user_id = sqlc.arg(user_id)
ORDER BY p.created_at DESC, p.id;

-- name: GetProjectRelationship :one
SELECT sqlc.embed(p), COALESCE(m.permission, '')::text AS permission
FROM projects p
LEFT JOIN project_memberships m ON m.project_id = p.id AND m.user_id = sqlc.arg(user_id)
WHERE p.id = sqlc.arg(project_id);

-- name: SetProjectPermission :execrows
INSERT INTO project_memberships (project_id, user_id, permission)
SELECT p.id, u.id, sqlc.arg(permission)
FROM projects p
CROSS JOIN users u
WHERE p.id = sqlc.arg(project_id) AND u.id = sqlc.arg(user_id)
ON CONFLICT (project_id, user_id) DO UPDATE SET permission = EXCLUDED.permission;

-- name: DeleteProjectMembership :exec
DELETE FROM project_memberships
WHERE project_id = $1 AND user_id = $2;
