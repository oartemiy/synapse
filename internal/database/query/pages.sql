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
    pg.id = sqlc.arg(page_id);
