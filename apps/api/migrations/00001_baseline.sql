-- Baseline. The migrator creates the DB_SCHEMA schema before goose runs and every connection's
-- search_path points at it, so migrations never name a schema. The first tables arrive with the
-- registration work (permissions, roles, users, sessions).

-- +goose Up
SELECT 1;

-- +goose Down
SELECT 1;
