-- name: RequestRepository :execrows
INSERT INTO gitlab_repositories(project_id,instance,issuer,namespace_id)
SELECT id,$2,$3,$4 FROM projects WHERE id=$1 AND owner_id=$5
ON CONFLICT(project_id) DO UPDATE SET next_attempt=now()
WHERE gitlab_repositories.instance=excluded.instance AND gitlab_repositories.issuer=excluded.issuer
AND gitlab_repositories.namespace_id=excluded.namespace_id;

-- name: RepositoryStatus :one
SELECT r.*, COALESCE((SELECT string_agg(u.username,', ' ORDER BY u.username)
FROM gitlab_pending_revocations d JOIN users u ON u.id=d.user_id WHERE d.project_id=r.project_id),'')::text AS revoking
FROM gitlab_repositories r WHERE r.project_id=$1;

-- name: NextRepository :one
SELECT * FROM gitlab_repositories WHERE next_attempt<=now() AND instance=$1 AND issuer=$2 AND namespace_id=$3
ORDER BY next_attempt LIMIT 1;

-- name: MarkAttempt :execrows
UPDATE gitlab_repositories SET attempted=true WHERE project_id=$1 AND NOT attempted;

-- name: SaveRemote :execrows
UPDATE gitlab_repositories SET remote_id=$2 WHERE project_id=$1 AND remote_id IS NULL;

-- name: SaveHook :exec
UPDATE gitlab_repositories SET hook_id=$2 WHERE project_id=$1;

-- name: CurrentVersion :one
SELECT desired FROM gitlab_repositories WHERE project_id=$1;

-- name: SyncResult :exec
WITH done AS (
UPDATE gitlab_repositories SET problem=sqlc.arg(problem),
checked_at=now(),next_attempt=now()+sqlc.arg(delay)::int*interval '1 second',
failures=CASE WHEN sqlc.arg(problem)='' THEN 0 ELSE failures+1 END,
applied=CASE WHEN sqlc.arg(problem)='' THEN desired ELSE applied END
WHERE gitlab_repositories.project_id=sqlc.arg(project_id) AND desired=sqlc.arg(desired)
RETURNING project_id,problem)
DELETE FROM gitlab_pending_revocations d USING done WHERE d.project_id=done.project_id AND done.problem='';

-- name: GitLabRoles :many
WITH wanted AS (
    SELECT owner_id AS uid,30 AS level FROM projects WHERE id=$1
    UNION ALL SELECT user_id,CASE role WHEN 'editor' THEN 30 ELSE 20 END FROM project_memberships WHERE project_id=$1
), known AS (
    SELECT user_id,remote_id FROM gitlab_users WHERE instance=$2 AND issuer=$3
)
SELECT COALESCE(k.remote_id,0)::bigint AS remote_id, COALESCE(w.level,0)::int AS access_level
FROM wanted w FULL JOIN known k ON k.user_id=w.uid;

-- name: RecordPush :execrows
WITH target AS (
SELECT p.id, r.remote_id,r.instance,r.issuer FROM projects p JOIN gitlab_repositories r ON p.id=r.project_id
WHERE r.binding=$1 AND r.remote_id=$2 AND r.instance=$3 AND r.issuer=$4 FOR UPDATE OF p
)
INSERT INTO project_events(project_id,kind,actor_id,gitlab_id,gitlab_actor,gitlab_ref,delivery)
SELECT t.id,'gitlab.push',u.user_id,t.remote_id,$5,$6,$7 FROM target t
LEFT JOIN gitlab_users u ON u.instance=t.instance AND u.issuer=t.issuer AND u.remote_id=$5
ON CONFLICT(project_id,delivery) DO NOTHING;

-- name: KnownDelivery :one
SELECT EXISTS (SELECT 1 FROM project_events e JOIN gitlab_repositories r ON r.project_id=e.project_id
WHERE r.binding=$1 AND e.gitlab_id=$2 AND e.delivery=$3 AND r.instance=$4 AND r.issuer=$5);
