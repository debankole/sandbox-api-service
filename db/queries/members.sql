-- name: AddProjectMember :execrows
-- Idempotent.
INSERT INTO project_members (project_id, user_id)
VALUES ($1, $2)
ON CONFLICT (project_id, user_id) DO NOTHING;

-- name: IsProjectMember :one
SELECT EXISTS (
    SELECT 1 FROM project_members WHERE project_id = $1 AND user_id = $2
);

-- name: ListProjectMembers :many
-- With keyset pagination.
SELECT u.*, m.created_at AS joined_at
FROM users u
JOIN project_members m ON m.user_id = u.id
WHERE m.project_id = $1
  AND (
    sqlc.narg('cursor_created_at')::timestamptz IS NULL
        OR (m.created_at, u.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.arg('cursor_id')::uuid)
    )
ORDER BY m.created_at DESC, u.id DESC
LIMIT sqlc.arg('page_limit');

-- name: ProjectForSandboxMember :one
SELECT s.project_id
FROM sandboxes s
JOIN project_members m ON m.project_id = s.project_id
WHERE s.id = $1 AND m.user_id = $2;
