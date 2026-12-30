-- An account's API key that its program refused is given to no run until it
-- is changed. refused_at is when the last run that met it was given the key.
ALTER TABLE account_api_keys ADD COLUMN refused_at {{TS}};
