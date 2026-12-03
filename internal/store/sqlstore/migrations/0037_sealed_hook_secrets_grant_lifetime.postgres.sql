-- The metrics token is kept sealed as well, marked plain here the same way
-- (the settings' SealPlain seals it).
UPDATE settings SET value = to_jsonb('plain:' || (value #>> '{}'))
WHERE name = 'metrics.token' AND jsonb_typeof(value) = 'string' AND value #>> '{}' <> '';
UPDATE integrations SET hook_secret = CASE state ->> 'hook_secret' WHEN '' THEN '' ELSE 'plain:' || (state ->> 'hook_secret') END,
    state = state - 'hook_secret'
WHERE kind = 'github' AND jsonb_typeof(state -> 'hook_secret') = 'string';
-- A person removed, suspended or disabled before this version left the
-- tokens they made for agents working; from this version those end with
-- them. The ones left over end now, as do those of an older archive when
-- it is restored.
UPDATE api_tokens SET revoked_at = (EXTRACT(EPOCH FROM now()) * 1000)::BIGINT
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
UPDATE decisions SET action_args = (SELECT jsonb_object_agg(j.key, CASE
        WHEN lower(replace(replace(j.key, 'ſ', 's'), 'K', 'k')) = (CASE decisions.action WHEN 'secret.set' THEN 'value' ELSE 'secret' END) AND j.value NOT IN ('null'::jsonb, '""'::jsonb) THEN '"•••"'::jsonb
        ELSE j.value END)
    FROM jsonb_each(decisions.action_args) j)
WHERE action IN ('secret.set', 'webhook.create', 'webhook.update', 'integration.create', 'integration.update') AND jsonb_typeof(action_args) = 'object' AND action_args <> '{}'::jsonb;
UPDATE events SET data = jsonb_set(data, '{row,action_args}', (SELECT jsonb_object_agg(j.key, CASE
        WHEN lower(replace(replace(j.key, 'ſ', 's'), 'K', 'k')) = (CASE events.data #>> '{row,action}' WHEN 'secret.set' THEN 'value' ELSE 'secret' END) AND j.value NOT IN ('null'::jsonb, '""'::jsonb) THEN '"•••"'::jsonb
        ELSE j.value END)
    FROM jsonb_each(events.data #> '{row,action_args}') j))
WHERE entity_type = 'decision' AND data #>> '{row,action}' IN ('secret.set', 'webhook.create', 'webhook.update', 'integration.create', 'integration.update')
    AND jsonb_typeof(data #> '{row,action_args}') = 'object' AND data #> '{row,action_args}' <> '{}'::jsonb;
UPDATE events SET data = jsonb_set(data, '{row,action_args}', '"•••"'::jsonb)
WHERE entity_type = 'decision' AND data #>> '{row,action}' LIKE 'decision.%' AND data #> '{row,action_args}' IS NOT NULL;
UPDATE audit_log SET data = (SELECT jsonb_object_agg(j.key, CASE
        WHEN lower(replace(replace(j.key, 'ſ', 's'), 'K', 'k')) IN ('secret', 'value', 'password', 'token', 'credentials', 'private_key') AND j.value NOT IN ('null'::jsonb, '""'::jsonb) THEN '"•••"'::jsonb
        ELSE j.value END)
    FROM jsonb_each(audit_log.data) j)
WHERE (action LIKE 'webhook.%' OR action LIKE 'integration.%' OR action LIKE 'secret.%') AND jsonb_typeof(data) = 'object' AND data <> '{}'::jsonb;
