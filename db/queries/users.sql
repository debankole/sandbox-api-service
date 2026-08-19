-- name: UpsertUserBySubject :one
INSERT INTO users (id, external_id, email)
VALUES ($1, $2, $3)
ON CONFLICT (external_id) DO UPDATE
    SET email      = excluded.email,
        updated_at = now()
RETURNING *;

-- name: GetUserBySubject :one
SELECT * FROM users WHERE external_id = $1;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;
