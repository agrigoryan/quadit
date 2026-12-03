-- An MCP client's grant lasts a while from when the person first let the
-- client in, however often its tokens are renewed: each pair it is given
-- carries that time on. The grants there are count from their own pair.
ALTER TABLE api_tokens ADD COLUMN granted_at {{TS}} NOT NULL DEFAULT 0;
UPDATE api_tokens SET granted_at = created_at WHERE kind = 'oauth';
-- A webhook's secret, and the secret GitHub signs an integration's events
-- with, are kept sealed with the install's secret, as the vault's are.
-- SQL cannot seal, so the ones there are marked plain here, and the server
-- seals what is marked when it starts (sealPlainHookSecrets). A restore of
-- an older archive marks its rows the same way. An integration's moves out
-- of what it keeps between syncs into a column of its own, which a sync
-- does not write.
UPDATE webhooks SET secret = 'plain:' || secret WHERE secret <> '';
ALTER TABLE integrations ADD COLUMN hook_secret TEXT NOT NULL DEFAULT '';
-- The audit log kept the metrics token as it was set; it is blanked.
UPDATE audit_log SET data = '"•••"' WHERE action = 'setting.changed' AND target_id = 'metrics.token' AND data IS NOT NULL;
-- An approval for another decision kept that one's arguments as sent,
-- secrets and all. None is taken from this version; the ones there are
-- blanked, and their events below.
UPDATE decisions SET action_args = '"•••"' WHERE action LIKE 'decision.%';
-- A repository source is set up only by an install admin, and syncs only
-- while whoever last set it still is one. The sources there were last set
-- by their makers.
ALTER TABLE doc_sources ADD COLUMN set_by TEXT NOT NULL DEFAULT '';
UPDATE doc_sources SET set_by = created_by;
