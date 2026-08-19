-- +goose Up
CREATE INDEX sandboxes_project_running_created_id_idx
    ON sandboxes (project_id, created_at, id)
    WHERE state = 'running';

-- +goose Down
DROP INDEX sandboxes_project_running_created_id_idx;
