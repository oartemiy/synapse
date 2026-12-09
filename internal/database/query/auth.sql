-- name: CreateUser :one
WITH new_user AS (
INSERT INTO users(username, password_hash)
    VALUES ($1, $2)
  RETURNING
    id, username
), assignment AS (
INSERT INTO user_roles(user_id, role)
  SELECT
    id,
    sqlc.arg(ROLE)
  FROM
    new_user
  RETURNING
    user_id, role
)
SELECT
  new_user.id,
  new_user.username,
  assignment.role
FROM
  new_user
  JOIN assignment ON assignment.user_id = new_user.id;

-- name: Credentials :one
SELECT
  id,
  password_hash
FROM
  users
WHERE
  username = $1;

-- name: UsernameByID :one
SELECT
  users.username
FROM
  users
  JOIN user_roles ON user_roles.user_id = users.id
WHERE
  users.id = $1;

-- name: StartSession :exec
INSERT INTO sessions(id, user_id, expires_at)
  VALUES ($1, $2, $3);

-- name: Session :one
SELECT
  users.id AS user_id,
  users.username,
  user_roles.role,
  sessions.authenticated_at
FROM
  sessions
  JOIN users ON users.id = sessions.user_id
  JOIN user_roles ON user_roles.user_id = users.id
WHERE
  sessions.id = $1
  AND sessions.expires_at > now();

-- name: DeleteSession :exec
DELETE FROM sessions
WHERE id = $1;

-- name: StoreKeys :exec
INSERT INTO oidc_keys(singleton, signing_key, token_key)
  VALUES (TRUE, $1, $2)
ON CONFLICT
  DO NOTHING;

-- name: Keys :one
SELECT
  signing_key,
  token_key
FROM
  oidc_keys
WHERE
  singleton;

-- name: CreateRequest :exec
INSERT INTO oidc_requests(id, browser_id, request, expires_at)
  VALUES ($1, $2, $3, $4);

-- name: RequestByID :one
SELECT
  r.id,
  r.browser_id,
  r.request,
  s.user_id,
  s.authenticated_at
FROM
  oidc_requests r
  LEFT JOIN sessions s ON r.session_id = s.id
    AND s.expires_at > now()
WHERE
  r.id = $1
  AND r.expires_at > now();

-- name: CompleteRequest :execrows
UPDATE
  oidc_requests r
SET
  session_id = s.id
FROM
  sessions s
WHERE
  r.id = sqlc.arg(request_id)
  AND r.browser_id = $1
  AND r.session_id IS NULL
  AND r.expires_at > now()
  AND s.id = sqlc.arg(session_id)
  AND s.expires_at > now();

-- name: SaveCode :execrows
UPDATE
  oidc_requests
SET
  code_hash = $2,
  code_expires_at = now() + interval '90 seconds'
WHERE
  id = $1
  AND browser_id = $3
  AND session_id IS NOT NULL
  AND code_hash IS NULL
  AND expires_at > now();

-- name: RequestByCode :one
SELECT
  r.id,
  r.browser_id,
  r.request,
  s.user_id,
  s.authenticated_at
FROM
  oidc_requests r
  JOIN sessions s ON s.id = r.session_id
WHERE
  r.code_hash = $1
  AND r.code_expires_at > now()
  AND r.expires_at > now()
  AND NOT r.consumed
  AND s.expires_at > now();

-- name: IssueAccessToken :execrows
WITH redeemed AS (
  UPDATE
    oidc_requests r
  SET
    consumed = TRUE
  FROM
    sessions s
  WHERE
    r.id = sqlc.arg(request_id)
    AND r.code_expires_at > now()
    AND r.expires_at > now()
    AND NOT r.consumed
    AND s.id = r.session_id
    AND s.expires_at > now()
  RETURNING
    r.session_id)
INSERT INTO oidc_access_tokens(id, session_id, client_id, scopes, expires_at, resource)
SELECT
  sqlc.arg(token_id),
  session_id,
  sqlc.arg(client_id),
  sqlc.arg(scopes),
  sqlc.arg(expires_at),
  sqlc.arg(resource)
FROM
  redeemed;

-- name: DeleteRequest :exec
DELETE FROM oidc_requests
WHERE id = $1;

-- name: DeclineRequest :execrows
DELETE FROM oidc_requests
WHERE id = $1
  AND browser_id = $2
  AND session_id IS NULL
  AND expires_at > now();

-- name: AccessToken :one
SELECT
  s.user_id,
  t.scopes,
  t.client_id,
  t.resource
FROM
  oidc_access_tokens t
  JOIN sessions s ON s.id = t.session_id
WHERE
  t.id = $1
  AND t.expires_at > now()
  AND s.expires_at > now();

-- name: ResourceToken :one
SELECT
  s.user_id,
  ur.role,
  t.client_id,
  t.scopes,
  t.expires_at
FROM
  oidc_access_tokens t
  JOIN sessions s ON s.id = t.session_id
  JOIN user_roles ur ON ur.user_id = s.user_id
WHERE
  t.id = $1
  AND t.resource = $2
  AND t.expires_at > now()
  AND s.expires_at > now();

-- name: RevokeToken :exec
DELETE FROM oidc_access_tokens
WHERE id = $1
  AND client_id = $2;

-- name: PurgeSessions :exec
DELETE FROM sessions
WHERE expires_at <= now();

-- name: PurgeRequests :exec
DELETE FROM oidc_requests
WHERE expires_at <= now();

-- name: PurgeTokens :exec
DELETE FROM oidc_access_tokens
WHERE expires_at <= now();
