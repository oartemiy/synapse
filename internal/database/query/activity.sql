-- name: InsertProjectEvent :exec
INSERT INTO project_events (
    project_id, kind, actor_id, page_id, revision, artifact_id, version_number,
    publication_id, subject_user_id, rule_before, rule_after, role_before, role_after
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13);

-- name: GetEventPosition :one
SELECT seq FROM project_events WHERE project_id = $1 AND event_id = $2;

-- name: ListProjectEvents :many
WITH me AS (
    SELECT p.id, p.owner_id = sqlc.arg(user_id) AS owns
    FROM projects p
    LEFT JOIN project_memberships m ON (m.project_id, m.user_id) = (p.id, sqlc.arg(user_id))
    WHERE p.id = sqlc.arg(project_id) AND (p.owner_id = sqlc.arg(user_id) OR m.role IN ('viewer','editor'))
), visible AS MATERIALIZED (
    SELECT e.*
    FROM project_events e
    JOIN me ON me.id = e.project_id
    WHERE e.project_id = sqlc.arg(project_id) AND e.seq <= sqlc.arg(upper_seq)
        AND CASE
            WHEN e.kind IN ('gitlab.push','page.created','page.updated','publication.created','publication.revoked') THEN true
            WHEN e.kind IN ('member.joined','member.role_changed','member.revoked') THEN me.owns
            WHEN e.kind IN ('permission.granted','permission.changed','permission.revoked','permission.reset','artifact.deleted')
                THEN me.owns
            WHEN e.kind IN ('artifact.added','artifact.version_added','artifact.details_updated')
                -- Both ID sets are NOT NULL. Avoid joining every historical version
                -- to its current ACL when a long run of files is hidden.
                THEN me.owns OR e.artifact_id NOT IN (
                    SELECT ap.artifact_id FROM artifact_permissions ap
                    WHERE ap.project_id = sqlc.arg(project_id) AND ap.user_id = sqlc.arg(user_id)
                        AND ap.access NOT IN ('view','edit')
                    UNION ALL
                    SELECT a.id FROM artifacts a
                    WHERE a.project_id = sqlc.arg(project_id) AND a.deleted_at IS NOT NULL
                )
            ELSE false
        END
    ORDER BY e.seq DESC
    LIMIT sqlc.arg(page_limit)
)
SELECT v.event_id, v.actor_id, v.kind, v.recorded_at, v.page_id, v.revision, v.artifact_id, v.version_number,
    v.publication_id, v.subject_user_id, v.rule_before, v.rule_after, v.role_before, v.role_after,
    f.deleted_at, COALESCE(ap.access, 'inherit')::text AS file_rule, COALESCE(author.username,'GitLab #'||v.gitlab_actor::text)::text AS actor_name, v.gitlab_id,v.gitlab_ref, COALESCE(recipient.username, '')::text AS subject_name,
    COALESCE(pg.title, '')::text AS page_title, COALESCE(NULLIF(f.display_name,''), latest.filename, '')::text AS file_label
FROM visible v
LEFT JOIN users author ON author.id = v.actor_id
LEFT JOIN users recipient ON recipient.id = v.subject_user_id
LEFT JOIN pages pg ON (pg.project_id, pg.id) = (v.project_id, v.page_id)
LEFT JOIN artifacts f ON (f.project_id, f.id) = (v.project_id, v.artifact_id)
LEFT JOIN artifact_permissions ap ON (ap.project_id, ap.artifact_id, ap.user_id)
    = (v.project_id, v.artifact_id, sqlc.arg(user_id))
LEFT JOIN LATERAL (
    SELECT av.filename FROM artifact_versions av
    WHERE av.project_id = f.project_id AND av.artifact_id = f.id AND f.display_name = ''
    ORDER BY av.version_number DESC LIMIT 1
) latest ON true
ORDER BY v.seq DESC;
