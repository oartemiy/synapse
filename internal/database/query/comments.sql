-- name: FindCommentRequest :one
SELECT * FROM comments WHERE project_id=$1 AND author_id=$2 AND request_id=$3;

-- name: InsertComment :one
INSERT INTO comments (project_id, page_id, artifact_id, revision, version_number, author_id, body, request_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING *;

-- name: GetCommentPosition :one
SELECT seq FROM comments
WHERE project_id=$1 AND id=$2 AND (page_id=$3 OR artifact_id=$4);

-- name: ListPageComments :many
SELECT sqlc.embed(c), u.username FROM comments c JOIN users u ON u.id=c.author_id
WHERE c.project_id=$1 AND c.page_id=$2 AND c.seq <= sqlc.arg(upper_seq)
ORDER BY c.seq DESC LIMIT sqlc.arg(page_limit);

-- name: ListArtifactComments :many
SELECT sqlc.embed(c), u.username FROM comments c JOIN users u ON u.id=c.author_id
WHERE c.project_id=$1 AND c.artifact_id=$2 AND c.seq <= sqlc.arg(upper_seq)
ORDER BY c.seq DESC LIMIT sqlc.arg(page_limit);
