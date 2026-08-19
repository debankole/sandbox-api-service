-- name: CreateProject :one
INSERT INTO projects (id, name, created_by)
VALUES ($1, $2, $3)
RETURNING *;

-- name: ListProjectsForUser :many
SELECT p.*
FROM projects p
JOIN project_members m ON m.project_id = p.id
WHERE m.user_id = $1
  AND (
    sqlc.narg('cursor_created_at')::timestamptz IS NULL
        OR (p.created_at, p.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.arg('cursor_id')::uuid)
    )
ORDER BY p.created_at DESC, p.id DESC
LIMIT sqlc.arg('page_limit');

-- name: GetProjectForMember :one
SELECT p.*
FROM projects p
JOIN project_members m ON m.project_id = p.id
WHERE p.id = $1 AND m.user_id = $2;
