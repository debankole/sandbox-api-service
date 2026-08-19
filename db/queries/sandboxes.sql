-- name: CreateSandboxCounter :exec
INSERT INTO project_sandbox_counters (project_id) VALUES ($1);

-- name: LockSandboxCounter :one
SELECT running_count
FROM project_sandbox_counters
WHERE project_id = $1
FOR UPDATE;

-- name: IncrementSandboxCounter :exec
UPDATE project_sandbox_counters
SET running_count = running_count + 1,
    updated_at    = now()
WHERE project_id = $1;

-- name: DecrementSandboxCounter :exec
UPDATE project_sandbox_counters
SET running_count = running_count - 1,
    updated_at    = now()
WHERE project_id = $1 AND running_count > 0;

-- name: InsertSandbox :one
INSERT INTO sandboxes (id, project_id, created_by, state, template, metadata)
VALUES ($1, $2, $3, 'running', $4, $5)
RETURNING *;

-- name: GetSandboxForMember :one
SELECT s.*
FROM sandboxes s
JOIN project_members m ON m.project_id = s.project_id
WHERE s.id = $1 AND m.user_id = $2;

-- name: MarkSandboxStopped :one
UPDATE sandboxes
SET state      = 'stopped',
    stopped_at = now(),
    updated_at = now()
WHERE id = $1 AND state = 'running'
RETURNING *;

-- name: ListSandboxesByProject :many
-- With keyset pagination.
SELECT *
FROM sandboxes
WHERE project_id = $1
  AND (sqlc.narg('state')::text IS NULL OR state = sqlc.narg('state')::text)
  AND (
    sqlc.narg('cursor_created_at')::timestamptz IS NULL
        OR (created_at, id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.arg('cursor_id')::uuid)
    )
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('page_limit');

-- name: CountRunningSandboxes :one
SELECT count(*) FROM sandboxes WHERE project_id = $1 AND state = 'running';
