-- An agent hears its person while it works. given_at is when an inbox item
-- was handed to a run that was under way; the run it names (run_id) once
-- the program took it. heard_at is when a run last took one so.
ALTER TABLE notifications ADD COLUMN given_at {{TS}};
ALTER TABLE runs ADD COLUMN heard_at {{TS}};

-- What a person types on the machine that runs the agents to sign a
-- program in for its runs, as the last probe worked it out.
ALTER TABLE programs ADD COLUMN sign_in_command TEXT NOT NULL DEFAULT '';
