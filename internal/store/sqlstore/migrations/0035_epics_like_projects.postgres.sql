-- A comment may be on an epic, and a link may be from one instead of a task.
ALTER TABLE comments ADD COLUMN epic_id {{ID}} REFERENCES epics (id);
ALTER TABLE comments DROP CONSTRAINT comments_subject_type_check;
ALTER TABLE comments ADD CONSTRAINT comments_subject_type_check CHECK (subject_type IN ('task', 'decision', 'decision_option', 'doc', 'doc_block', 'epic'));
ALTER TABLE task_links ADD COLUMN epic_id {{ID}} REFERENCES epics (id);
ALTER TABLE task_links ALTER COLUMN task_id DROP NOT NULL;
CREATE INDEX task_links_epic ON task_links (epic_id);
