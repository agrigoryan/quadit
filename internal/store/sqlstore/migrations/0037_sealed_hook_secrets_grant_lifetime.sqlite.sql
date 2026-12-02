UPDATE integrations SET state = json_set(state, '$.hook_secret', 'plain:' || json_extract(state, '$.hook_secret'))
WHERE kind = 'github' AND json_valid(state) AND json_extract(state, '$.hook_secret') <> '';
-- A person removed, suspended or disabled before this version left the
-- tokens they made for agents working; from this version those end with
-- them. The ones left over end now, as do those of an older archive when
-- it is restored.
UPDATE api_tokens SET revoked_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
WHERE revoked_at IS NULL AND created_by <> user_id AND (
    created_by IN (SELECT id FROM users WHERE disabled_at IS NOT NULL OR deleted_at IS NOT NULL)
    OR NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = api_tokens.workspace_id AND m.user_id = api_tokens.created_by
        AND m.removed_at IS NULL AND m.suspended_at IS NULL));
