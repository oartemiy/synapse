-- name: ProjectInviteeID :one
SELECT
    id
FROM
    users
WHERE
    username = $1;

-- name: CreateProjectInvitation :one
INSERT INTO project_invitations(id, project_id, invitee_id)
SELECT
    sqlc.arg(id)::text,
    sqlc.arg(project_id)::text,
    sqlc.arg(invitee_id)::integer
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
    p.name AS project_name
FROM
    project_invitations i
    JOIN projects p ON p.id = i.project_id
WHERE
    i.invitee_id = (SELECT u.id FROM users u WHERE u.subject = $1)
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
    AND i.invitee_id = (SELECT u.id FROM users u WHERE u.subject = sqlc.arg(subject))
FOR NO KEY UPDATE
    OF p;

-- name: AcceptProjectInvitation :one
WITH consumed AS (
    DELETE FROM project_invitations i
    WHERE i.id = sqlc.arg(id)
        AND i.invitee_id = (SELECT u.id FROM users u WHERE u.subject = sqlc.arg(subject))
    RETURNING
        project_id,
        invitee_id)
INSERT INTO project_memberships(project_id, user_id, permission)
SELECT
    project_id,
    invitee_id,
    'read'
FROM
    consumed
RETURNING
    project_id;

-- name: DeleteProjectInvitation :exec
DELETE FROM project_invitations
WHERE project_invitations.project_id = $1
    AND project_invitations.invitee_id = (SELECT u.id FROM users u WHERE u.subject = sqlc.arg(subject));
