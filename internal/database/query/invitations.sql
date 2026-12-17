-- name: ProjectInviteeID :one
SELECT
    id
FROM
    users
WHERE
    username = $1;

-- name: CreateProjectInvitation :one
INSERT INTO project_invitations(project_id, invitee_id, role)
SELECT
    sqlc.arg(project_id)::uuid,
    sqlc.arg(invitee_id)::uuid,
    sqlc.arg(role)::text
WHERE
    NOT EXISTS (
        SELECT
            1
        FROM
            project_memberships
        WHERE
            project_id = sqlc.arg(project_id)
            AND user_id = sqlc.arg(invitee_id))
ON CONFLICT (project_id,
    invitee_id)
    DO NOTHING
RETURNING
    id;

-- name: ListProjectInvitations :many
SELECT
    i.id,
    i.project_id,
    p.name AS project_name,
    i.role
FROM
    project_invitations i
    JOIN projects p ON p.id = i.project_id
WHERE
    i.invitee_id = $1
ORDER BY
    i.created_at DESC,
    i.id;

-- name: LockProjectForInvitation :one
SELECT
    p.id
FROM
    projects p
    JOIN project_invitations i ON i.project_id = p.id
WHERE
    i.id = sqlc.arg(id)
    AND i.invitee_id = sqlc.arg(invitee_id)
FOR NO KEY UPDATE
    OF p;

-- name: AcceptProjectInvitation :one
WITH consumed AS (
    DELETE FROM project_invitations i
    WHERE i.id = sqlc.arg(id)
        AND i.invitee_id = sqlc.arg(invitee_id)
    RETURNING
        project_id,
        invitee_id,
        role)
INSERT INTO project_memberships(project_id, user_id, role)
SELECT
    project_id,
    invitee_id,
    role
FROM
    consumed
RETURNING project_id, user_id, role;

-- name: DeleteProjectInvitation :exec
DELETE FROM project_invitations
WHERE project_invitations.project_id = $1
    AND project_invitations.invitee_id = sqlc.arg(invitee_id);
