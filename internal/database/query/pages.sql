-- name: GetPageRelationship :one
SELECT
    sqlc.embed(pg),
    p.owner_id,
    COALESCE(m.role, '')::text AS role
FROM
    pages pg
    JOIN projects p ON p.id = pg.project_id
    LEFT JOIN project_memberships m ON m.project_id = pg.project_id
        AND m.user_id = sqlc.arg(user_id)
WHERE
    pg.id = sqlc.arg(page_id)
    AND (sqlc.narg(project_id)::uuid IS NULL OR pg.project_id = sqlc.narg(project_id))
    AND (p.owner_id = sqlc.arg(user_id) OR m.user_id IS NOT NULL);

-- name: ListProjectPages :many
SELECT
    sqlc.embed(p),
    COALESCE(m.role, '')::text AS role,
    pg.id AS page_id,
    COALESCE(pg.title, '')::text AS page_title
FROM
    projects p
    LEFT JOIN project_memberships m ON m.project_id = p.id
        AND m.user_id = sqlc.arg(user_id)
    LEFT JOIN pages pg ON pg.project_id = p.id
WHERE
    p.id = sqlc.arg(project_id)
    AND (p.owner_id = sqlc.arg(user_id) OR m.user_id IS NOT NULL)
ORDER BY
    pg.title, pg.id;

-- name: CreatePage :one
INSERT INTO pages (project_id, title, content)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetPageRevision :one
SELECT revision
FROM pages
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(page_id);

-- name: PageEditState :one
SELECT revision, (title IS DISTINCT FROM sqlc.arg(title)::text OR content IS DISTINCT FROM sqlc.arg(content)::text)::boolean AS changed
FROM pages WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(page_id);

-- name: UpdatePage :one
UPDATE pages
SET title = sqlc.arg(title), content = sqlc.arg(content), revision = revision + 1
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(page_id)
    AND revision = sqlc.arg(revision)
RETURNING revision;
