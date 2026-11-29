-- Instance settings (plan sections 4 and 9). This draft creates the table and the one value that
-- must exist from the first start: the public instanceSalt of plan section 3.2, 32 random bytes
-- stored as base64url, created once and never changed (re-running leaves it as it is). The
-- UI-managed keys of section 9.1 arrive with the administration work.
-- gen_random_uuid() draws from PostgreSQL's strong random source; two v4 UUIDs give 244 random bits.

-- +goose Up
CREATE TABLE IF NOT EXISTS settings (
    key        text PRIMARY KEY,
    value      jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by text NOT NULL
);

INSERT INTO settings (key, value, created_by, updated_by)
SELECT 'instance.salt',
       to_jsonb(rtrim(translate(encode(decode(
           replace(gen_random_uuid()::text, '-', '') || replace(gen_random_uuid()::text, '-', ''),
           'hex'), 'base64'), '+/', '-_'), '=')),
       'system', 'system'
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS settings;
