-- Indexes for what is looked up often or under a workspace's write lock,
-- which until now read the whole table, or every row of the workspace.
-- What mentions a task or page, from where (a page's mentions of tasks).
CREATE INDEX refs_from_scope ON refs (from_scope_id, to_id);
-- A task's inbox items, when it is purged or moved.
CREATE INDEX notifications_task ON notifications (workspace_id, task_id);
-- The feed of one member's private events, of one actor's, of one project's.
CREATE INDEX events_audience ON events (workspace_id, audience_id, seq);
CREATE INDEX events_actor ON events (workspace_id, actor_id, seq);
CREATE INDEX events_project ON events (workspace_id, project_id, seq);
-- A page's comments in order.
CREATE INDEX comments_doc ON comments (doc_id, created_seq);
-- Tasks changed since a point of the feed, of a milestone, held by a lease.
CREATE INDEX tasks_updated ON tasks (workspace_id, updated_seq);
CREATE INDEX tasks_milestone ON tasks (milestone_id);
CREATE INDEX tasks_lease_holder ON tasks (workspace_id, lease_holder_id);
-- Whether a file is still shown anywhere.
CREATE INDEX attachments_file ON attachments (file_id);
-- Claims whose lease ran out, sessions and one-time links that ended.
CREATE INDEX resource_claims_lease ON resource_claims (state, lease_until);
CREATE INDEX sessions_expires ON sessions (expires_at);
CREATE INDEX one_time_tokens_expires ON one_time_tokens (expires_at);
-- A sync pass under way, of a GitHub integration or a repository: until
-- when the server running it may (0: none runs). Another server, or a run
-- asked for by hand or by a webhook, leaves it alone until then; the pass
-- stops by then and clears it when done.
ALTER TABLE integrations ADD COLUMN sync_until {{TS}} NOT NULL DEFAULT 0;
ALTER TABLE doc_sources ADD COLUMN sync_until {{TS}} NOT NULL DEFAULT 0;
