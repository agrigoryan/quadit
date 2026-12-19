-- Entity ids unique across kinds and across purges within a workspace (R2):
-- every id created (client-supplied or server-generated) is recorded here and
-- kept across PurgeTrash (removed only when the whole workspace is purged).
-- The backfills follow with no comment ahead of them so UpgradeLoaded also
-- populates entity_ids when restoring archives made before schema 54.
CREATE TABLE entity_ids (
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    id           {{ID}} NOT NULL,
    kind         TEXT   NOT NULL,
    PRIMARY KEY (workspace_id, id)
);
INSERT INTO entity_ids (workspace_id, id, kind) SELECT id, id, 'workspace' FROM workspaces WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, user_id, 'member' FROM members WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'project' FROM projects WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'project_source' FROM project_sources WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'status' FROM statuses WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'label' FROM labels WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'thread' FROM threads WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'epic' FROM epics WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'milestone' FROM milestones WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'cycle' FROM cycles WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'task' FROM tasks WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'chat' FROM chats WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'relation' FROM task_relations WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'worktree' FROM worktrees WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'run' FROM runs WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'handoff' FROM handoffs WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'decision' FROM decisions WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'option' FROM decision_options WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'operation' FROM operations WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'doc' FROM docs WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'block' FROM doc_blocks WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'property' FROM db_properties WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'dbview' FROM db_views WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'doc_source' FROM doc_sources WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'message' FROM messages WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'view' FROM views WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'link' FROM task_links WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'template' FROM templates WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'preference' FROM preferences WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'file' FROM files WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'attachment' FROM attachments WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'emoji' FROM custom_emoji WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'webhook' FROM webhooks WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'rule' FROM rules WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'integration' FROM integrations WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'resource' FROM resources WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'claim' FROM resource_claims WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, id, 'secret' FROM secrets WHERE TRUE ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, scope_id, scope_type FROM events WHERE scope_type IN ('task', 'chat', 'doc', 'epic', 'project') AND scope_id IS NOT NULL ON CONFLICT DO NOTHING;
INSERT INTO entity_ids (workspace_id, id, kind) SELECT workspace_id, entity_id, entity_type FROM events WHERE entity_type IN ('task', 'chat', 'doc', 'epic', 'project', 'message', 'decision', 'option', 'attachment', 'block', 'link', 'relation', 'milestone', 'cycle', 'label', 'status', 'view', 'template', 'preference', 'file', 'emoji', 'webhook', 'rule', 'integration', 'resource', 'claim', 'secret', 'property', 'dbview', 'doc_source', 'worktree', 'run', 'handoff', 'operation', 'project_source', 'member') AND entity_id IS NOT NULL ON CONFLICT DO NOTHING;
