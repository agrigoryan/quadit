-- The metrics token is kept sealed as well, marked plain here the same way
-- (the settings' SealPlain seals it).
UPDATE settings SET value = json_quote('plain:' || json_extract(value, '$'))
WHERE name = 'metrics.token' AND json_valid(value) AND json_type(value) = 'text' AND json_extract(value, '$') <> '';
UPDATE integrations SET hook_secret = CASE json_extract(state, '$.hook_secret') WHEN '' THEN '' ELSE 'plain:' || json_extract(state, '$.hook_secret') END,
    state = json_remove(state, '$.hook_secret')
WHERE kind = 'github' AND json_valid(state) AND json_type(state, '$.hook_secret') = 'text';
-- A person removed, suspended or disabled before this version left the
-- tokens they made for agents working; from this version those end with
-- them. The ones left over end now, as do those of an older archive when
-- it is restored.
UPDATE api_tokens SET revoked_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
WHERE revoked_at IS NULL AND created_by <> user_id AND (
    created_by IN (SELECT id FROM users WHERE disabled_at IS NOT NULL OR deleted_at IS NOT NULL)
    OR NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = api_tokens.workspace_id AND m.user_id = api_tokens.created_by
        AND m.removed_at IS NULL AND m.suspended_at IS NULL));
-- An approval kept the arguments of the change it was for as they were
-- sent, and its events carried them: a secret's value, a webhook's or an
-- integration's secret with them. From this version it keeps a keyed
-- digest of each. Those of before are blanked, in whatever case their
-- names were sent (with the long s and the Kelvin sign Go's decoder reads
-- as s and k): an approval still open for one no longer matches its
-- change, and is asked again. The audit log blanked those names only as
-- written in lower case; the others are blanked now.
UPDATE decisions SET action_args = (SELECT json_group_object(j.key, CASE
        WHEN lower(replace(replace(j.key, 'ſ', 's'), 'K', 'k')) = (CASE decisions.action WHEN 'secret.set' THEN 'value' ELSE 'secret' END) AND j.type <> 'null' AND NOT (j.type = 'text' AND j.atom = '') THEN '•••'
        WHEN j.type IN ('true', 'false', 'null') THEN json(j.type)
        WHEN j.type IN ('object', 'array') THEN json(j.value)
        ELSE j.value END)
    FROM json_each(decisions.action_args) j)
WHERE action IN ('secret.set', 'webhook.create', 'webhook.update', 'integration.create', 'integration.update') AND json_valid(action_args) AND json_type(action_args) = 'object';
UPDATE events SET data = json_set(data, '$.row.action_args', json((SELECT json_group_object(j.key, CASE
        WHEN lower(replace(replace(j.key, 'ſ', 's'), 'K', 'k')) = (CASE json_extract(events.data, '$.row.action') WHEN 'secret.set' THEN 'value' ELSE 'secret' END) AND j.type <> 'null' AND NOT (j.type = 'text' AND j.atom = '') THEN '•••'
        WHEN j.type IN ('true', 'false', 'null') THEN json(j.type)
        WHEN j.type IN ('object', 'array') THEN json(j.value)
        ELSE j.value END)
    FROM json_each(events.data, '$.row.action_args') j)))
WHERE entity_type = 'decision' AND json_valid(data) AND json_extract(data, '$.row.action') IN ('secret.set', 'webhook.create', 'webhook.update', 'integration.create', 'integration.update')
    AND json_type(data, '$.row.action_args') = 'object';
UPDATE events SET data = json_set(data, '$.row.action_args', '•••')
WHERE entity_type = 'decision' AND json_valid(data) AND json_extract(data, '$.row.action') LIKE 'decision.%' AND json_type(data, '$.row.action_args') IS NOT NULL;
UPDATE audit_log SET data = (SELECT json_group_object(j.key, CASE
        WHEN lower(replace(replace(j.key, 'ſ', 's'), 'K', 'k')) IN ('secret', 'value', 'password', 'token', 'credentials', 'private_key') AND j.type <> 'null' AND NOT (j.type = 'text' AND j.atom = '') THEN '•••'
        WHEN j.type IN ('true', 'false', 'null') THEN json(j.type)
        WHEN j.type IN ('object', 'array') THEN json(j.value)
        ELSE j.value END)
    FROM json_each(audit_log.data) j)
WHERE (action LIKE 'webhook.%' OR action LIKE 'integration.%' OR action LIKE 'secret.%') AND json_valid(data) AND json_type(data) = 'object';
