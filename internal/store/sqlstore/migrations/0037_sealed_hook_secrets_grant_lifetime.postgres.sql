UPDATE integrations SET state = jsonb_set(state, '{hook_secret}', to_jsonb('plain:' || (state ->> 'hook_secret')))
WHERE kind = 'github' AND state ->> 'hook_secret' <> '';
