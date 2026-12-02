UPDATE integrations SET state = json_set(state, '$.hook_secret', 'plain:' || json_extract(state, '$.hook_secret'))
WHERE kind = 'github' AND json_valid(state) AND json_extract(state, '$.hook_secret') <> '';
