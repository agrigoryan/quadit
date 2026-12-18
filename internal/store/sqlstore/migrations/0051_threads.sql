-- Threads in the middle (contract C17). Everything that is a timeline
-- hangs on a thread; a task, a chat, an epic and a page each own exactly
-- one, by its own id (thread_id), never by sharing the owner's. The
-- children carry one owner column, thread_id: messages (comments before),
-- decisions, the agents' sessions (conversations before), hand-offs,
-- files, inbox items. What a message is ON inside its thread (a decision,
-- an option, a block of a page) is an anchor of its own, never an owner.
-- Copies a child keeps of its parent (a run's thread and agent, an
-- owner's project on its thread) are held by composite keys.
--
-- No data is carried: every release is at schema 38, refused by this
-- version and brought in by quadit import-old; schemas 39 to 50 were never
-- released (store.OldestSchema refuses them). The tables are dropped and
-- made again, so both dialects end with the same constraints. The guard
-- below refuses a database that holds rows in them.
CREATE TEMPORARY TABLE quadit_0051_needs_an_empty_database (rows_found {{INT}} CHECK (rows_found IS NULL));
INSERT INTO quadit_0051_needs_an_empty_database SELECT 1 WHERE EXISTS (SELECT 1 FROM tasks) OR EXISTS (SELECT 1 FROM docs)
    OR EXISTS (SELECT 1 FROM epics) OR EXISTS (SELECT 1 FROM comments) OR EXISTS (SELECT 1 FROM conversations)
    OR EXISTS (SELECT 1 FROM runs) OR EXISTS (SELECT 1 FROM decisions) OR EXISTS (SELECT 1 FROM attachments)
    OR EXISTS (SELECT 1 FROM notifications) OR EXISTS (SELECT 1 FROM handoffs) OR EXISTS (SELECT 1 FROM milestones)
    OR EXISTS (SELECT 1 FROM task_links) OR EXISTS (SELECT 1 FROM doc_sources) OR EXISTS (SELECT 1 FROM run_items)
    OR EXISTS (SELECT 1 FROM run_transcripts) OR EXISTS (SELECT 1 FROM decision_options) OR EXISTS (SELECT 1 FROM task_labels)
    OR EXISTS (SELECT 1 FROM task_relations) OR EXISTS (SELECT 1 FROM doc_blocks) OR EXISTS (SELECT 1 FROM doc_versions)
    OR EXISTS (SELECT 1 FROM db_properties) OR EXISTS (SELECT 1 FROM db_views);
DROP TABLE quadit_0051_needs_an_empty_database;

-- Leaves first: a table goes before every table it refers to.
DROP TABLE run_items;
DROP TABLE run_transcripts;
DROP TABLE runs;
DROP TABLE conversations;
DROP TABLE handoffs;
DROP TABLE notifications;
DROP TABLE attachments;
DROP TABLE comments;
DROP TABLE decision_options;
DROP TABLE decisions;
DROP TABLE task_labels;
DROP TABLE task_relations;
DROP TABLE task_links;
DROP TABLE doc_blocks;
DROP TABLE doc_versions;
DROP TABLE db_properties;
DROP TABLE db_views;
DROP TABLE doc_sources;
DROP TABLE docs;
DROP TABLE tasks;
DROP TABLE milestones;
DROP TABLE epics;

-- A thread: the timeline of one owner. Its kind says which table the
-- owner is in, and its workspace is the owner's, both held by each
-- owner's key on (thread_id, thread_kind, workspace_id); its project is
-- the owner's (NULL for a page with none), held by each owner's deferred
-- key on (thread_id, project_id). A NULL project on either side is checked
-- by neither database (a key with a NULL in it holds by itself): the
-- engine is the only writer of threads and owners and gives both the same
-- project, and the health check (store.Unowned, the admin's
-- threads_without_owner) counts a thread whose project is not its owner's.
CREATE TABLE threads (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    project_id   {{ID}} REFERENCES projects (id),
    kind         TEXT NOT NULL CHECK (kind IN ('task', 'chat', 'epic', 'doc')),
    created_at   {{TS}} NOT NULL,
    UNIQUE (id, kind, workspace_id),
    UNIQUE (id, project_id)
);

CREATE TABLE epics (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id     {{ID}} NOT NULL UNIQUE,
    thread_kind   TEXT NOT NULL DEFAULT 'epic' CHECK (thread_kind = 'epic'),
    project_id    {{ID}} NOT NULL REFERENCES projects (id),
    name          TEXT NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    state         TEXT NOT NULL CHECK (state IN ('planned', 'active', 'paused', 'done', 'canceled')),
    priority      {{INT}} NOT NULL DEFAULT 0,
    lead_id       {{ID}} REFERENCES users (id),
    color         TEXT NOT NULL DEFAULT '',
    icon          TEXT NOT NULL DEFAULT '',
    start_on      TEXT,
    target_on     TEXT,
    rank          TEXT NOT NULL,
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    created_at    {{TS}} NOT NULL,
    updated_at    {{TS}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    completed_at  {{TS}},
    deleted_at    {{TS}},
    FOREIGN KEY (thread_id, thread_kind, workspace_id) REFERENCES threads (id, kind, workspace_id),
    FOREIGN KEY (thread_id, project_id) REFERENCES threads (id, project_id) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX epics_project ON epics (project_id, rank);

CREATE TABLE milestones (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    epic_id       {{ID}} NOT NULL REFERENCES epics (id),
    name          TEXT NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    target_on     TEXT,
    rank          TEXT NOT NULL,
    created_at    {{TS}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}}
);
CREATE INDEX milestones_epic ON milestones (epic_id, rank);

CREATE TABLE tasks (
    id               {{ID}} PRIMARY KEY,
    workspace_id     {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id        {{ID}} NOT NULL UNIQUE,
    thread_kind      TEXT NOT NULL DEFAULT 'task' CHECK (thread_kind = 'task'),
    project_id       {{ID}} NOT NULL REFERENCES projects (id),
    number           {{INT}} NOT NULL,
    key              TEXT NOT NULL,
    title            TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    status_id        {{ID}} NOT NULL REFERENCES statuses (id),
    priority         {{INT}} NOT NULL DEFAULT 0 CHECK (priority BETWEEN 0 AND 4),
    assignee_id      {{ID}} REFERENCES users (id),
    waiting_on_id    {{ID}} REFERENCES users (id),
    asked_by         {{ID}} REFERENCES users (id),
    waiting_outside  {{BOOL}} NOT NULL DEFAULT FALSE,
    waiting_on_note  TEXT NOT NULL DEFAULT '',
    parent_id        {{ID}} REFERENCES tasks (id),
    epic_id          {{ID}} REFERENCES epics (id),
    milestone_id     {{ID}} REFERENCES milestones (id),
    cycle_id         {{ID}} REFERENCES cycles (id),
    estimate         {{INT}},
    label_ids        {{JSON}},
    lease_holder_id  {{ID}} REFERENCES users (id),
    lease_until      {{TS}},
    handoff_limit    {{INT}},
    rank             TEXT NOT NULL,
    due_on           TEXT,
    extras           {{JSON}},
    created_by       {{ID}} NOT NULL REFERENCES users (id),
    created_at       {{TS}} NOT NULL,
    updated_at       {{TS}} NOT NULL,
    started_at       {{TS}},
    completed_at     {{TS}},
    canceled_at      {{TS}},
    created_seq      {{BIGINT}} NOT NULL,
    updated_seq      {{BIGINT}} NOT NULL,
    activity_seq     {{BIGINT}} NOT NULL,
    archived_at      {{TS}},
    deleted_at       {{TS}},
    deleted_by       {{ID}} REFERENCES users (id),
    FOREIGN KEY (thread_id, thread_kind, workspace_id) REFERENCES threads (id, kind, workspace_id),
    FOREIGN KEY (thread_id, project_id) REFERENCES threads (id, project_id) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX tasks_activity ON tasks (workspace_id, activity_seq);
CREATE INDEX tasks_assignee ON tasks (workspace_id, assignee_id);
CREATE INDEX tasks_cycle ON tasks (cycle_id);
CREATE INDEX tasks_epic ON tasks (epic_id);
CREATE UNIQUE INDEX tasks_key ON tasks (workspace_id, key);
CREATE INDEX tasks_lease_holder ON tasks (workspace_id, lease_holder_id);
CREATE INDEX tasks_milestone ON tasks (milestone_id);
CREATE UNIQUE INDEX tasks_number ON tasks (project_id, number);
CREATE INDEX tasks_parent ON tasks (parent_id);
CREATE INDEX tasks_status ON tasks (project_id, status_id, rank);
CREATE INDEX tasks_updated ON tasks (workspace_id, updated_seq);
CREATE INDEX tasks_waiting_on ON tasks (workspace_id, waiting_on_id);

-- A chat: an agent's conversation with its person about a project. Its
-- key is C-<number>, numbered by the workspace (workspaces.chat_counter).
CREATE TABLE chats (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id    {{ID}} NOT NULL UNIQUE,
    thread_kind  TEXT NOT NULL DEFAULT 'chat' CHECK (thread_kind = 'chat'),
    project_id   {{ID}} NOT NULL REFERENCES projects (id),
    number       {{BIGINT}} NOT NULL,
    title        TEXT NOT NULL,
    agent_id     {{ID}} NOT NULL REFERENCES users (id),
    created_by   {{ID}} NOT NULL REFERENCES users (id),
    extras       {{JSON}},
    created_at   {{TS}} NOT NULL,
    created_seq  {{BIGINT}} NOT NULL,
    updated_seq  {{BIGINT}} NOT NULL,
    activity_seq {{BIGINT}} NOT NULL,
    archived_at  {{TS}},
    deleted_at   {{TS}},
    deleted_by   {{ID}} REFERENCES users (id),
    UNIQUE (workspace_id, number),
    FOREIGN KEY (thread_id, thread_kind, workspace_id) REFERENCES threads (id, kind, workspace_id),
    FOREIGN KEY (thread_id, project_id) REFERENCES threads (id, project_id) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX chats_activity ON chats (workspace_id, activity_seq);
CREATE INDEX chats_creator ON chats (workspace_id, created_by);
CREATE INDEX chats_project ON chats (project_id);
ALTER TABLE workspaces ADD COLUMN chat_counter {{BIGINT}} NOT NULL DEFAULT 0;

CREATE TABLE docs (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id     {{ID}} NOT NULL UNIQUE,
    thread_kind   TEXT NOT NULL DEFAULT 'doc' CHECK (thread_kind = 'doc'),
    parent_id     {{ID}} REFERENCES docs (id),
    kind          TEXT NOT NULL DEFAULT 'page' CHECK (kind IN ('page', 'database', 'row')),
    title         TEXT NOT NULL DEFAULT '',
    icon          TEXT NOT NULL DEFAULT '',
    cover         TEXT NOT NULL DEFAULT '',
    project_id    {{ID}} REFERENCES projects (id),
    owner_id      {{ID}} REFERENCES users (id),
    shared_with   {{JSON}},
    generated     TEXT NOT NULL DEFAULT '',
    memory_of     {{ID}} REFERENCES users (id),
    props         {{JSON}},
    -- No key to doc_sources: the purge removes a source before the pages
    -- that name it.
    source_id     {{ID}},
    source_path   TEXT NOT NULL DEFAULT '',
    source_hash   TEXT NOT NULL DEFAULT '',
    rank          TEXT NOT NULL,
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    created_at    {{TS}} NOT NULL,
    updated_by    {{ID}} REFERENCES users (id),
    updated_at    {{TS}} NOT NULL,
    created_seq   {{BIGINT}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    content_seq   {{BIGINT}} NOT NULL,
    archived_at   {{TS}},
    deleted_at    {{TS}},
    FOREIGN KEY (thread_id, thread_kind, workspace_id) REFERENCES threads (id, kind, workspace_id),
    FOREIGN KEY (thread_id, project_id) REFERENCES threads (id, project_id) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX docs_parent ON docs (workspace_id, parent_id, rank);
CREATE INDEX docs_source ON docs (source_id, source_path);

CREATE TABLE doc_sources (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    root_doc_id   {{ID}} NOT NULL REFERENCES docs (id),
    repo          TEXT NOT NULL,
    branch        TEXT NOT NULL DEFAULT '',
    subdir        TEXT NOT NULL DEFAULT '',
    authority     TEXT NOT NULL DEFAULT 'repo',
    write_mode    TEXT NOT NULL DEFAULT 'commit',
    set_by        TEXT NOT NULL DEFAULT '',
    last_commit   TEXT NOT NULL DEFAULT '',
    last_sync_at  {{TS}},
    sync_until    {{TS}} NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    created_at    {{TS}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}}
);

CREATE TABLE doc_blocks (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    doc_id        {{ID}} NOT NULL REFERENCES docs (id),
    parent_id     {{ID}},
    rank          TEXT NOT NULL,
    type          TEXT NOT NULL,
    props         {{JSON}},
    content       {{JSON}},
    plain         TEXT NOT NULL DEFAULT '',
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    updated_by    {{ID}} NOT NULL REFERENCES users (id),
    created_seq   {{BIGINT}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}}
);
CREATE INDEX doc_blocks_doc ON doc_blocks (doc_id, parent_id, rank);

CREATE TABLE doc_versions (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    doc_id        {{ID}} NOT NULL REFERENCES docs (id),
    seq           {{BIGINT}} NOT NULL,
    label         TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL DEFAULT '',
    snapshot      {{JSON}},
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    created_at    {{TS}} NOT NULL
);
CREATE INDEX doc_versions_doc ON doc_versions (doc_id, seq);

CREATE TABLE db_properties (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    database_id   {{ID}} NOT NULL REFERENCES docs (id),
    name          TEXT NOT NULL,
    type          TEXT NOT NULL,
    config        {{JSON}},
    rank          TEXT NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}}
);
CREATE INDEX db_properties_db ON db_properties (database_id, rank);

CREATE TABLE db_views (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    database_id   {{ID}} NOT NULL REFERENCES docs (id),
    name          TEXT NOT NULL,
    type          TEXT NOT NULL,
    config        {{JSON}},
    rank          TEXT NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}}
);
CREATE INDEX db_views_db ON db_views (database_id, rank);

CREATE TABLE task_labels (
    task_id       {{ID}} NOT NULL REFERENCES tasks (id),
    label_id      {{ID}} NOT NULL REFERENCES labels (id),
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    PRIMARY KEY (task_id, label_id)
);
CREATE INDEX task_labels_label ON task_labels (label_id);

CREATE TABLE task_relations (
    id               {{ID}} PRIMARY KEY,
    workspace_id     {{ID}} NOT NULL REFERENCES workspaces (id),
    task_id          {{ID}} NOT NULL REFERENCES tasks (id),
    related_task_id  {{ID}} NOT NULL REFERENCES tasks (id),
    type             TEXT NOT NULL CHECK (type IN ('blocks', 'relates', 'duplicates')),
    created_by       {{ID}} NOT NULL REFERENCES users (id),
    created_at       {{TS}} NOT NULL,
    CHECK (task_id <> related_task_id)
);
CREATE UNIQUE INDEX task_relations_pair ON task_relations (task_id, related_task_id, type);
CREATE INDEX task_relations_reverse ON task_relations (related_task_id);

-- A link is a task's or an epic's, never a chat's.
CREATE TABLE task_links (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    task_id       {{ID}} REFERENCES tasks (id),
    epic_id       {{ID}} REFERENCES epics (id),
    kind          TEXT NOT NULL CHECK (kind IN ('branch', 'commit', 'pr', 'issue', 'url', 'doc')),
    url           TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL DEFAULT '',
    repo          TEXT NOT NULL DEFAULT '',
    ref           TEXT NOT NULL DEFAULT '',
    state         TEXT NOT NULL DEFAULT '',
    checks        TEXT NOT NULL DEFAULT '',
    data          {{JSON}},
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    created_at    {{TS}} NOT NULL,
    updated_at    {{TS}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}},
    CHECK ((task_id IS NULL) <> (epic_id IS NULL))
);
CREATE INDEX task_links_epic ON task_links (epic_id);
CREATE INDEX task_links_ref ON task_links (workspace_id, kind, repo, ref);
CREATE INDEX task_links_task ON task_links (task_id);

-- A decision is asked in a task's or a chat's thread (the engine's rule).
CREATE TABLE decisions (
    id                     {{ID}} PRIMARY KEY,
    workspace_id           {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id              {{ID}} NOT NULL REFERENCES threads (id),
    kind                   TEXT NOT NULL CHECK (kind IN ('choice', 'approval')),
    question               TEXT NOT NULL,
    details                TEXT NOT NULL DEFAULT '',
    action                 TEXT NOT NULL DEFAULT '',
    action_args            {{JSON}},
    action_used_at         {{TS}},
    approver_projects      {{JSON}},
    state                  TEXT NOT NULL CHECK (state IN ('open', 'picked', 'sent_back', 'not_needed')),
    asked_id               {{ID}} REFERENCES users (id),
    unclear_note           TEXT NOT NULL DEFAULT '',
    recommendation         TEXT NOT NULL DEFAULT '',
    outcome                TEXT CHECK (outcome IN ('as_is', 'with_changes', 'none', 'approved', 'declined')),
    outcome_note           TEXT NOT NULL DEFAULT '',
    decided_by             {{ID}} REFERENCES users (id),
    decided_at             {{TS}},
    rank                   TEXT NOT NULL,
    created_by             {{ID}} NOT NULL REFERENCES users (id),
    created_at             {{TS}} NOT NULL,
    updated_at             {{TS}} NOT NULL,
    created_seq            {{BIGINT}} NOT NULL,
    updated_seq            {{BIGINT}} NOT NULL,
    deleted_at             {{TS}},
    UNIQUE (id, thread_id)
);
CREATE INDEX decisions_open ON decisions (workspace_id, state);
CREATE INDEX decisions_thread ON decisions (thread_id, rank);

CREATE TABLE decision_options (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    decision_id   {{ID}} NOT NULL REFERENCES decisions (id),
    label         TEXT NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    rank          TEXT NOT NULL,
    created_at    {{TS}} NOT NULL,
    deleted_at    {{TS}},
    UNIQUE (id, decision_id)
);
CREATE INDEX decision_options_decision ON decision_options (decision_id, rank);
-- The options a decision names, added once their table is there (Postgres
-- names no table before it is made). Deferred: an option is written after
-- its decision, and the purge takes the options before the decision.
ALTER TABLE decisions ADD COLUMN recommended_option_id {{ID}} REFERENCES decision_options (id) DEFERRABLE INITIALLY DEFERRED;
ALTER TABLE decisions ADD COLUMN picked_option_id {{ID}} REFERENCES decision_options (id) DEFERRABLE INITIALLY DEFERRED;

-- An agent's session in a thread (a task's or a chat's: the engine's
-- rule): the program's session its runs go on in, which computer and
-- folder made it, and a generation that grows each time it starts afresh.
CREATE TABLE agent_sessions (
    id             {{ID}} PRIMARY KEY,
    workspace_id   {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id      {{ID}} NOT NULL REFERENCES threads (id),
    agent_id       {{ID}} NOT NULL REFERENCES users (id),
    program        TEXT NOT NULL DEFAULT '',
    native_session TEXT NOT NULL DEFAULT '',
    session_state  TEXT NOT NULL CHECK (session_state IN ('none', 'ok', 'lost')),
    runner_id      {{ID}} REFERENCES runners (id),
    folder_label   TEXT NOT NULL DEFAULT '',
    folder_mode    TEXT CHECK (folder_mode IN ('in_place', 'worktree', 'main')), -- NULL until its first run starts
    generation     {{INT}} NOT NULL DEFAULT 0,
    created_at     {{TS}} NOT NULL,
    updated_seq    {{BIGINT}} NOT NULL,
    UNIQUE (thread_id, agent_id),
    UNIQUE (id, thread_id, agent_id)
);

-- A run is one turn of a session. Its thread and agent are the session's,
-- held by the key on (session_id, thread_id, agent_id); its project is
-- where it worked, which stays when its task moves.
CREATE TABLE runs (
    id                {{ID}} PRIMARY KEY,
    workspace_id      {{ID}} NOT NULL REFERENCES workspaces (id),
    session_id        {{ID}} NOT NULL,
    thread_id         {{ID}} NOT NULL,
    agent_id          {{ID}} NOT NULL REFERENCES users (id),
    project_id        {{ID}} NOT NULL REFERENCES projects (id),
    state             TEXT NOT NULL CHECK (state IN ('requested', 'claimed', 'running', 'done', 'failed', 'stopped', 'not_started')),
    reason            TEXT NOT NULL DEFAULT '',
    cause_seq         {{BIGINT}} NOT NULL DEFAULT 0,
    cause_type        TEXT NOT NULL DEFAULT '',
    by_agent          {{BOOL}} NOT NULL DEFAULT FALSE,
    asked_by          {{ID}} REFERENCES users (id),
    -- A run's predecessors are checked at commit, so that an archive or
    -- an import may load a run before the one it continues or retries.
    continues_run     {{ID}} REFERENCES runs (id) DEFERRABLE INITIALLY DEFERRED,
    retry_of          {{ID}} REFERENCES runs (id) DEFERRABLE INITIALLY DEFERRED,
    line              {{ID}},
    generation        {{INT}} NOT NULL DEFAULT 0,
    runner_id         {{ID}} REFERENCES runners (id),
    -- No key to accounts: an account goes with its computer, and the run
    -- keeps which it ran with.
    account_id        {{ID}},
    claim_id          {{ID}},
    claimed_until     {{TS}},
    attempt           {{INT}} NOT NULL DEFAULT 1,
    program           TEXT NOT NULL DEFAULT '',
    program_session   TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    place             {{JSON}},
    changes           {{INT}} NOT NULL DEFAULT 0,
    tasks_made        {{INT}} NOT NULL DEFAULT 0,
    requested_at      {{TS}} NOT NULL,
    claimed_at        {{TS}},
    accepted_at       {{TS}},
    ended_at          {{TS}},
    stop_requested_at {{TS}},
    stop_requested_by {{ID}} REFERENCES users (id),
    stop_confirmed    {{BOOL}},
    forced            {{BOOL}} NOT NULL DEFAULT FALSE,
    forced_at         {{TS}},
    resets_at         {{TS}},
    machine_name      TEXT NOT NULL DEFAULT '',
    folder_label      TEXT NOT NULL DEFAULT '',
    summary           TEXT NOT NULL DEFAULT '',
    usage             {{JSON}},
    files             {{JSON}},
    files_more        {{INT}} NOT NULL DEFAULT 0,
    updated_seq       {{BIGINT}} NOT NULL,
    FOREIGN KEY (session_id, thread_id, agent_id) REFERENCES agent_sessions (id, thread_id, agent_id)
);
CREATE INDEX runs_agent ON runs (agent_id, requested_at);
CREATE INDEX runs_claims ON runs (workspace_id, state, asked_by, requested_at, id);
CREATE INDEX runs_clock ON runs (state, claimed_until) WHERE state IN ('claimed', 'running');
CREATE INDEX runs_line ON runs (workspace_id, line);
CREATE UNIQUE INDEX runs_open ON runs (session_id) WHERE state IN ('requested', 'claimed', 'running');
CREATE INDEX runs_runner ON runs (runner_id, state);
CREATE INDEX runs_session ON runs (session_id, requested_at);
CREATE INDEX runs_thread ON runs (thread_id, requested_at);

CREATE TABLE run_items (
    -- No key to workspaces, as in 0044: a transcript is written outside
    -- the workspace's lock, and on Postgres a key to the workspace's row
    -- (FOR KEY SHARE) would wait on every write of the workspace (FOR UPDATE).
    workspace_id {{ID}} NOT NULL,
    run_id       {{ID}} NOT NULL REFERENCES runs (id),
    ordinal      {{BIGINT}} NOT NULL,
    rev          {{BIGINT}} NOT NULL,
    kind         TEXT NOT NULL,
    parent       {{BIGINT}},
    state        TEXT NOT NULL,
    tool         TEXT NOT NULL DEFAULT '',
    title        TEXT NOT NULL DEFAULT '',
    body         TEXT NOT NULL DEFAULT '',
    meta         {{JSON}},
    started_at   {{TS}},
    ended_at     {{TS}},
    PRIMARY KEY (run_id, ordinal)
);
CREATE INDEX run_items_rev ON run_items (run_id, rev);

CREATE TABLE run_transcripts (
    run_id       {{ID}} PRIMARY KEY REFERENCES runs (id),
    workspace_id {{ID}} NOT NULL, -- no key to workspaces, as run_items
    rev          {{BIGINT}} NOT NULL DEFAULT 0,
    usage        {{JSON}},
    stage        TEXT NOT NULL DEFAULT '',
    updated_at   {{TS}} NOT NULL DEFAULT 0
);

-- A message in a thread. What it is on inside the thread is an anchor: a
-- decision of the same thread, an option of that decision, or a block of
-- the page (with the words it started on, quote; detached once an edit
-- took them out: then it stands for the page as a whole). A reply carries
-- its root's anchor; replies are one level deep (the engine's rule).
CREATE TABLE messages (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id    {{ID}} NOT NULL REFERENCES threads (id),
    parent_id    {{ID}},
    decision_id  {{ID}},
    option_id    {{ID}},
    -- Deferred: an edit places its threads on blocks it writes after.
    block_id     {{ID}} REFERENCES doc_blocks (id) DEFERRABLE INITIALLY DEFERRED,
    quote        TEXT,
    detached_at  {{TS}},
    resolved_at  {{TS}},
    kind         TEXT NOT NULL DEFAULT 'plain' CHECK (kind IN ('plain', 'result')),
    extras       {{JSON}},
    run_id       {{ID}} REFERENCES runs (id),
    author_id    {{ID}} NOT NULL REFERENCES users (id),
    body         TEXT NOT NULL,
    created_at   {{TS}} NOT NULL,
    edited_at    {{TS}},
    created_seq  {{BIGINT}} NOT NULL,
    updated_seq  {{BIGINT}} NOT NULL,
    deleted_at   {{TS}},
    UNIQUE (id, thread_id),
    -- Checked at commit: an archive or an import may load a reply before
    -- its parent.
    FOREIGN KEY (parent_id, thread_id) REFERENCES messages (id, thread_id) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (decision_id, thread_id) REFERENCES decisions (id, thread_id),
    FOREIGN KEY (option_id, decision_id) REFERENCES decision_options (id, decision_id),
    CHECK (option_id IS NULL OR decision_id IS NOT NULL),
    CHECK (decision_id IS NULL OR block_id IS NULL),
    CHECK (detached_at IS NULL OR block_id IS NULL)
);
CREATE INDEX messages_thread ON messages (thread_id, created_seq);
CREATE INDEX messages_decision ON messages (decision_id) WHERE decision_id IS NOT NULL;
CREATE INDEX messages_block ON messages (block_id) WHERE block_id IS NOT NULL;
CREATE INDEX messages_parent ON messages (parent_id) WHERE parent_id IS NOT NULL;

-- A file in a thread: of the owner itself when it has no anchor, else on
-- a message, a decision or an option of that thread.
CREATE TABLE attachments (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    file_id      {{ID}} NOT NULL REFERENCES files (id),
    thread_id    {{ID}} NOT NULL REFERENCES threads (id),
    message_id   {{ID}},
    decision_id  {{ID}},
    option_id    {{ID}},
    role         TEXT NOT NULL DEFAULT '',
    caption      TEXT NOT NULL DEFAULT '',
    rank         TEXT NOT NULL,
    created_by   {{ID}} NOT NULL REFERENCES users (id),
    created_at   {{TS}} NOT NULL,
    deleted_at   {{TS}},
    FOREIGN KEY (message_id, thread_id) REFERENCES messages (id, thread_id),
    FOREIGN KEY (decision_id, thread_id) REFERENCES decisions (id, thread_id),
    FOREIGN KEY (option_id, decision_id) REFERENCES decision_options (id, decision_id),
    CHECK (option_id IS NULL OR decision_id IS NOT NULL),
    CHECK (message_id IS NULL OR decision_id IS NULL)
);
CREATE INDEX attachments_thread ON attachments (thread_id, rank);
CREATE INDEX attachments_message ON attachments (message_id) WHERE message_id IS NOT NULL;
CREATE INDEX attachments_decision ON attachments (decision_id) WHERE decision_id IS NOT NULL;
CREATE INDEX attachments_file ON attachments (file_id);

-- A task handed off by a thread (a chat's, in behaviour): made, or
-- assigned to someone, by a run in it, or one level down.
CREATE TABLE handoffs (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id    {{ID}} NOT NULL REFERENCES threads (id),
    task_id      {{ID}} NOT NULL REFERENCES tasks (id),
    run_id       {{ID}} REFERENCES runs (id),
    how          TEXT NOT NULL CHECK (how IN ('created', 'assigned')),
    outcome      TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('', 'done', 'cancelled', 'waiting_on_person', 'failed_twice', 'left_open')),
    told         {{JSON}},
    told_at      {{TS}},
    created_at   {{TS}} NOT NULL,
    updated_seq  {{BIGINT}} NOT NULL,
    UNIQUE (thread_id, task_id)
);
CREATE INDEX handoffs_task ON handoffs (workspace_id, task_id);

-- An inbox item. thread_id is what it is about (none for a plain message
-- to a member); entity_type and entity_id point at the thing inside.
CREATE TABLE notifications (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    user_id      {{ID}} NOT NULL REFERENCES users (id),
    seq          {{BIGINT}} NOT NULL,
    type         TEXT NOT NULL CHECK (type IN ('assigned', 'mentioned', 'waiting_on', 'decision_asked', 'picked', 'unclear',
        'replied', 'comment', 'result', 'status', 'not_needed', 'epic_changed', 'handoff')),
    actor_id     {{ID}} NOT NULL REFERENCES users (id),
    thread_id    {{ID}} REFERENCES threads (id),
    entity_type  TEXT NOT NULL DEFAULT '',
    entity_id    {{ID}},
    title        TEXT NOT NULL DEFAULT '',
    snippet      TEXT NOT NULL DEFAULT '',
    addressed    {{BOOL}} NOT NULL DEFAULT FALSE,
    asked_by     {{ID}} REFERENCES users (id),
    -- Deferred: an item that starts no run is written with the run it
    -- ended at once, before it.
    run_id       {{ID}} REFERENCES runs (id) DEFERRABLE INITIALLY DEFERRED,
    created_at   {{TS}} NOT NULL,
    read_at      {{TS}},
    archived_at  {{TS}}
);
CREATE INDEX notifications_pending ON notifications (user_id, thread_id) WHERE run_id IS NULL AND asked_by IS NOT NULL;
CREATE INDEX notifications_run ON notifications (run_id) WHERE run_id IS NOT NULL;
CREATE INDEX notifications_thread ON notifications (workspace_id, thread_id);
CREATE INDEX notifications_unread ON notifications (user_id, read_at);
CREATE INDEX notifications_user ON notifications (workspace_id, user_id, seq);
