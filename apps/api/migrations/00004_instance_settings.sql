-- UI-managed instance settings (plan section 9.1): one row per key with its default. Existing rows
-- are left as they are, so re-running never resets a value an administrator chose. Values are JSON
-- scalars; bounds are enforced in code (services.Settings), never only in the UI.

-- +goose Up
INSERT INTO settings (key, value, created_by, updated_by) VALUES
    ('registration.autoApprove', 'false'::jsonb, 'system', 'system'),
    ('limits.textItemBytes', '4194304'::jsonb, 'system', 'system'),
    ('limits.fileBytes', '2147483648'::jsonb, 'system', 'system'),
    ('limits.vaultBytes', '10737418240'::jsonb, 'system', 'system'),
    ('limits.itemsPerVault', '100'::jsonb, 'system', 'system'),
    ('vault.defaultLifetimeHours', '5'::jsonb, 'system', 'system'),
    ('vault.maxLifetimeHours', '168'::jsonb, 'system', 'system'),
    ('accounts.retentionDays', '90'::jsonb, 'system', 'system')
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DELETE FROM settings WHERE key IN (
    'registration.autoApprove', 'limits.textItemBytes', 'limits.fileBytes', 'limits.vaultBytes',
    'limits.itemsPerVault', 'vault.defaultLifetimeHours', 'vault.maxLifetimeHours',
    'accounts.retentionDays'
);
