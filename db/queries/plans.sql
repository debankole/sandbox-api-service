-- name: GetPlan :one
SELECT * FROM plans WHERE id = $1;

-- name: GetProjectPlan :one
SELECT pl.*
FROM plans pl
JOIN projects p ON p.plan_id = pl.id
WHERE p.id = $1;
