BEGIN;

-- Match the existing query.draft.generate Tool contract. The permission
-- update trigger invalidates current holders, including custom roles.
UPDATE system.permissions
SET delegable = true
WHERE permission_key = 'copilot.sql.execute' AND owner_module = 'copilot'
  AND action = 'execute' AND status = 'active' AND NOT delegable
  AND allowed_scope_types = ARRAY['tenant']::text[];

COMMIT;
