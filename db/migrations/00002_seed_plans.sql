-- +goose Up
INSERT INTO plans (id, name, max_concurrent_sandboxes, requests_per_minute, burst)
VALUES ('free', 'Free', 3, 60, 30),
       ('pro', 'Pro', 50, 600, 300);

-- +goose Down
DELETE FROM plans WHERE id IN ('free', 'pro');
