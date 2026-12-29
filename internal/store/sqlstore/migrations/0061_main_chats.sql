-- Every project and every person of a workspace has one main chat, made
-- with it from now on; here, for those there already. A chat keeps the
-- seq its agent's context starts at (0060); a run, the feed's seq as of its
-- grant; a session, that of the last run its program took up, so that the
-- next is told what was said after it; a hand-off, the person its outcome's
-- run is for: a person's chat's own, else the one whose run made it. Statements that change rows follow another
-- at once, with no comment ahead, so that they are run again on the rows of
-- an archive made before this version (UpgradeLoaded).
CREATE UNIQUE INDEX chats_main_project ON chats (project_id) WHERE main AND project_id IS NOT NULL;
CREATE UNIQUE INDEX chats_main_person ON chats (workspace_id, person_id) WHERE main AND person_id IS NOT NULL;
CREATE INDEX chats_project ON chats (project_id);
CREATE INDEX chats_person ON chats (workspace_id, person_id);
ALTER TABLE agent_sessions ADD COLUMN seen_seq {{BIGINT}} NOT NULL DEFAULT 0 CHECK (seen_seq >= 0);
ALTER TABLE runs ADD COLUMN given_seq {{BIGINT}} NOT NULL DEFAULT 0 CHECK (given_seq >= 0);
ALTER TABLE handoffs ADD COLUMN asked_by {{ID}} REFERENCES users (id);
UPDATE handoffs SET asked_by = COALESCE((SELECT c.person_id FROM chats c WHERE c.thread_id = handoffs.thread_id),
        (SELECT r.asked_by FROM runs r WHERE r.id = handoffs.run_id))
    WHERE asked_by IS NULL AND run_id IS NOT NULL;
UPDATE agent_sessions SET seen_seq = COALESCE((SELECT MAX(m.created_seq) FROM messages m WHERE m.thread_id = agent_sessions.thread_id
        AND m.created_at <= (SELECT MAX(r.claimed_at) FROM runs r WHERE r.session_id = agent_sessions.id AND r.accepted_at IS NOT NULL)), 0)
    WHERE session_state = 'ok' AND seen_seq = 0 AND thread_id IN (SELECT thread_id FROM chats);
INSERT INTO threads (id, workspace_id, project_id, kind, created_at)
    SELECT {{NEW_ID}}, p.workspace_id, p.id, 'chat', p.created_at FROM projects p
    WHERE NOT EXISTS (SELECT 1 FROM chats c WHERE c.project_id = p.id AND c.main);
INSERT INTO threads (id, workspace_id, project_id, kind, created_at)
    SELECT {{NEW_ID}}, m.workspace_id, NULL, 'chat', m.created_at FROM members m
    WHERE m.kind = 'person' AND NOT EXISTS (SELECT 1 FROM chats c WHERE c.workspace_id = m.workspace_id AND c.person_id = m.user_id AND c.main);
INSERT INTO chats (id, workspace_id, thread_id, project_id, person_id, main, number, created_at, created_seq, updated_seq, activity_seq)
    SELECT {{NEW_ID}}, t.workspace_id, t.id, t.project_id, p.user_id, TRUE,
        w.chat_counter + ROW_NUMBER() OVER (PARTITION BY t.workspace_id ORDER BY t.created_at, t.id), t.created_at, w.seq, w.seq, w.seq
    FROM (SELECT id, workspace_id, project_id, created_at,
            CASE WHEN project_id IS NULL THEN ROW_NUMBER() OVER (PARTITION BY workspace_id, project_id ORDER BY id) END AS place
        FROM threads WHERE kind = 'chat' AND NOT EXISTS (SELECT 1 FROM chats c WHERE c.thread_id = threads.id)) t
    JOIN workspaces w ON w.id = t.workspace_id
    LEFT JOIN (SELECT workspace_id, user_id, ROW_NUMBER() OVER (PARTITION BY workspace_id ORDER BY user_id) AS place
        FROM members m WHERE kind = 'person'
            AND NOT EXISTS (SELECT 1 FROM chats c WHERE c.workspace_id = m.workspace_id AND c.person_id = m.user_id AND c.main)) p
        ON p.workspace_id = t.workspace_id AND p.place = t.place;
UPDATE workspaces SET chat_counter = (SELECT MAX(c.number) FROM chats c WHERE c.workspace_id = workspaces.id)
    WHERE chat_counter < (SELECT MAX(c.number) FROM chats c WHERE c.workspace_id = workspaces.id);
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'chat' FROM chats WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'thread' FROM threads WHERE kind = 'chat' ON CONFLICT DO NOTHING;
