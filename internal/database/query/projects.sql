-- name: CreateProject :one
INSERT INTO projects(id, name, owner_id)
    VALUES ($1, $2, (SELECT u.id FROM users u WHERE u.subject = sqlc.arg(owner_subject)))
RETURNING
    *;

-- name: ListProjectRelationships :many
WITH actor AS (
    SELECT u.id FROM users u WHERE u.subject = sqlc.arg(subject)
), related AS (
    SELECT
        id AS project_id
    FROM
        projects
    WHERE
        owner_id = (SELECT id FROM actor)
    UNION
    SELECT
        project_id
    FROM
        project_memberships
    WHERE
        user_id = (SELECT id FROM actor))
SELECT
    sqlc.embed(p),
    owner.subject AS owner_subject,
    COALESCE(m.permission, '')::text AS permission
FROM
    related
    JOIN projects p ON p.id = related.project_id
    JOIN users owner ON owner.id = p.owner_id
    LEFT JOIN project_memberships m ON m.project_id = p.id
        AND m.user_id = (SELECT id FROM actor)
    ORDER BY
        p.created_at DESC,
        p.id;

-- name: GetProjectRelationship :one
SELECT
    sqlc.embed(p),
    owner.subject AS owner_subject,
    COALESCE(m.permission, '')::text AS permission
FROM
    projects p
    JOIN users owner ON owner.id = p.owner_id
    LEFT JOIN project_memberships m ON m.project_id = p.id
        AND m.user_id = (SELECT u.id FROM users u WHERE u.subject = sqlc.arg(subject))
WHERE
    p.id = sqlc.arg(project_id);

-- name: UpdateProjectPermission :execrows
UPDATE
    project_memberships
SET
    permission = sqlc.arg(permission)
WHERE
    project_id = sqlc.arg(project_id)
    AND project_memberships.user_id = (SELECT u.id FROM users u WHERE u.subject = sqlc.arg(subject));

-- name: LockProject :one
SELECT
    p.id, p.name, p.owner_id, owner.subject AS owner_subject
FROM
    projects p
    JOIN users owner ON owner.id = p.owner_id
WHERE
    p.id = $1
FOR NO KEY UPDATE OF p;

-- name: DeleteProjectMembership :exec
DELETE FROM project_memberships
WHERE project_memberships.project_id = $1
    AND project_memberships.user_id = (SELECT u.id FROM users u WHERE u.subject = sqlc.arg(subject));
