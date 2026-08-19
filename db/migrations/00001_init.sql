-- +goose Up
CREATE TABLE plans (
    id                       text PRIMARY KEY,
    name                     text        NOT NULL,
    max_concurrent_sandboxes integer     NOT NULL,
    requests_per_minute      integer     NOT NULL,
    burst                    integer     NOT NULL,
    created_at               timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
    id          uuid PRIMARY KEY,
    external_id text        NOT NULL UNIQUE,
    email       text        NOT NULL UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE projects (
    id         uuid PRIMARY KEY,
    name       text        NOT NULL,
    plan_id    text        NOT NULL DEFAULT 'free' REFERENCES plans (id),
    created_by uuid        NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE project_members (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id)
);

-- Serves "list the projects this user belongs to".
CREATE INDEX project_members_user_id_idx ON project_members (user_id);

CREATE TABLE sandboxes (
    id         uuid PRIMARY KEY,
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    created_by uuid        NOT NULL REFERENCES users (id),
    state      text        NOT NULL CHECK (state IN ('running', 'stopped')),
    template   text        NOT NULL DEFAULT 'base',
    metadata   jsonb       NOT NULL DEFAULT '{}',
    started_at timestamptz NOT NULL DEFAULT now(),
    stopped_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Keyset pagination: equality on project_id, then the sort columns.
CREATE INDEX sandboxes_project_created_id_idx ON sandboxes (project_id, created_at, id);


CREATE TABLE project_sandbox_counters (
    project_id    uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    running_count integer     NOT NULL DEFAULT 0 CHECK (running_count >= 0),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE project_sandbox_counters;
DROP TABLE sandboxes;
DROP TABLE project_members;
DROP TABLE projects;
DROP TABLE users;
DROP TABLE plans;
