-- name: CreateProject :one
INSERT INTO projects(name, owner_id)
    VALUES ($1, $2)
RETURNING
    *;

-- name: ListProjectRelationships :many
WITH related AS (
    SELECT
        id AS project_id
    FROM
        projects
    WHERE
        owner_id = sqlc.arg(user_id)
    UNION
    SELECT
        project_id
    FROM
        project_memberships
    WHERE
        user_id = sqlc.arg(user_id))
SELECT
    sqlc.embed(p),
    COALESCE(m.role, '')::text AS role
FROM
    related
    JOIN projects p ON p.id = related.project_id
    LEFT JOIN project_memberships m ON m.project_id = p.id
        AND m.user_id = sqlc.arg(user_id)
    ORDER BY
        p.created_at DESC,
        p.id;

-- name: GetProjectRelationship :one
SELECT
    sqlc.embed(p),
    COALESCE(m.role, '')::text AS role
FROM
    projects p
    LEFT JOIN project_memberships m ON m.project_id = p.id
        AND m.user_id = sqlc.arg(user_id)
WHERE
    p.id = sqlc.arg(project_id)
    AND (p.owner_id = sqlc.arg(user_id) OR m.user_id IS NOT NULL);

-- name: UpdateProjectMemberRole :execrows
UPDATE
    project_memberships
SET
    role = sqlc.arg(role)
WHERE
    project_id = sqlc.arg(project_id)
    AND project_memberships.user_id = sqlc.arg(user_id);

-- name: LockProject :one
SELECT
    p.id, p.name, p.owner_id
FROM
    projects p
WHERE
    p.id = $1
FOR NO KEY UPDATE OF p;

-- name: DeleteProjectMembership :one
DELETE FROM project_memberships
WHERE project_memberships.project_id = $1
    AND project_memberships.user_id = sqlc.arg(user_id)
RETURNING role;

-- name: GetProjectMemberRole :one
SELECT role
FROM project_memberships
WHERE project_id = sqlc.arg(project_id) AND user_id = sqlc.arg(user_id);
