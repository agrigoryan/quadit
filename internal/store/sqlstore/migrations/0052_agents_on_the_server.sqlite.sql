-- SQLite's part of 0052. SQLite changes a table's columns and keys by
-- making it again: each of the five is empty (the guard), and is made
-- again from 0051's text with section 6a's edits.

DROP TABLE api_tokens;
CREATE TABLE api_tokens (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    user_id       {{ID}} NOT NULL REFERENCES users (id),
    name          TEXT NOT NULL,
    token_hash    TEXT NOT NULL,
    prefix        TEXT NOT NULL,
    scopes        TEXT NOT NULL DEFAULT '',
    kind          TEXT NOT NULL DEFAULT 'token',
    client_id     TEXT NOT NULL DEFAULT '',
    refresh_hash  TEXT,
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    created_at    {{TS}} NOT NULL,
    expires_at    {{TS}},
    last_used_at  {{TS}},
    revoked_at    {{TS}},
    granted_at    {{TS}} NOT NULL DEFAULT 0,
    run_id        {{ID}}
);
CREATE UNIQUE INDEX api_tokens_hash ON api_tokens (token_hash);
CREATE INDEX api_tokens_user ON api_tokens (workspace_id, user_id);
CREATE INDEX api_tokens_run ON api_tokens (run_id);

DROP TABLE runs;
DROP TABLE agent_sessions;
CREATE TABLE agent_sessions (
    id             {{ID}} PRIMARY KEY,
    workspace_id   {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id      {{ID}} NOT NULL,
    agent_id       {{ID}} NOT NULL REFERENCES users (id),
    program        TEXT NOT NULL DEFAULT '',
    native_session TEXT NOT NULL DEFAULT '',
    session_state  TEXT NOT NULL DEFAULT 'none' CHECK (session_state IN ('none', 'ok')),
    folder         TEXT NOT NULL DEFAULT '',
    binding        {{BIGINT}},                -- the binding whose program home keeps the native session; another's is not resumed
    file_mark      TEXT NOT NULL DEFAULT '',
    plan           {{JSON}},
    generation     {{INT}} NOT NULL DEFAULT 0 CHECK (generation >= 0),
    created_at     {{TS}} NOT NULL,
    updated_seq    {{BIGINT}} NOT NULL,
    FOREIGN KEY (thread_id, workspace_id) REFERENCES threads (id, workspace_id),
    UNIQUE (thread_id, agent_id),
    UNIQUE (id, thread_id, agent_id),
    CHECK ((session_state = 'none') = (native_session = '')),
    CHECK ((session_state = 'none') = (program = '')),
    CHECK ((session_state = 'none') = (folder = '')),
    CHECK ((session_state = 'none') = (binding IS NULL)),
    CHECK (session_state = 'ok' OR (file_mark = '' AND plan IS NULL))
);

CREATE TABLE runs (
    id                {{ID}} PRIMARY KEY,
    workspace_id      {{ID}} NOT NULL REFERENCES workspaces (id),
    session_id        {{ID}} NOT NULL,
    thread_id         {{ID}} NOT NULL,
    agent_id          {{ID}} NOT NULL REFERENCES users (id),
    project_id        {{ID}} REFERENCES projects (id),
    state             TEXT NOT NULL CHECK (state IN ('requested', 'claimed', 'running', 'done', 'failed', 'stopped', 'not_started')),
    reason            TEXT NOT NULL DEFAULT '',
    cause_seq         {{BIGINT}} NOT NULL DEFAULT 0,
    cause_type        TEXT NOT NULL DEFAULT '',
    by_agent          {{BOOL}} NOT NULL DEFAULT FALSE,
    line              {{ID}},
    asked_by          {{ID}} REFERENCES users (id),
    continues_run     {{ID}} REFERENCES runs (id) DEFERRABLE INITIALLY DEFERRED,
    retry_of          {{ID}} REFERENCES runs (id) DEFERRABLE INITIALLY DEFERRED,
    generation        {{INT}} NOT NULL DEFAULT 0,
    account_id        {{ID}} REFERENCES accounts (id),
    login_seq         {{BIGINT}} NOT NULL DEFAULT 0 CHECK (login_seq >= 0),
    claim_id          {{ID}},
    fence             {{BIGINT}} NOT NULL DEFAULT 0 CHECK (fence >= 0),
    binding           {{BIGINT}} NOT NULL DEFAULT 0 CHECK (binding >= 0),
    claim_end         TEXT NOT NULL DEFAULT '' CHECK (claim_end IN ('', 'give_up')),
    session_gen       {{INT}} NOT NULL DEFAULT 0 CHECK (session_gen >= 0),
    attempt           {{INT}} NOT NULL DEFAULT 1,
    program           TEXT NOT NULL DEFAULT '',
    program_session   TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    place             {{JSON}},
    changes           {{INT}} NOT NULL DEFAULT 0,
    tasks_made        {{INT}} NOT NULL DEFAULT 0,
    session_lost      {{BOOL}} NOT NULL DEFAULT FALSE CHECK (session_lost IN (FALSE, TRUE)),
    requested_at      {{TS}} NOT NULL,
    claimed_at        {{TS}},
    preparing_at      {{TS}},
    launched_at       {{TS}},
    accepted_at       {{TS}},
    ended_at          {{TS}},
    reaped_at         {{TS}},
    stop_requested_at {{TS}},
    stop_requested_by {{ID}} REFERENCES users (id),
    stop_confirmed    {{BOOL}},
    forced            {{BOOL}} NOT NULL DEFAULT FALSE,
    forced_at         {{TS}},
    resets_at         {{TS}},
    summary           TEXT NOT NULL DEFAULT '',
    usage             {{JSON}},
    files             {{JSON}},
    files_more        {{INT}} NOT NULL DEFAULT 0,
    -- a busy host lock met before the launch (C19z d): given up, back to requested at its Reaped, not granted before not_before
    not_before        {{TS}},
    busy_reason       TEXT CHECK (busy_reason IN ('source_busy', 'tree_busy')),
    busy_count        {{INT}} NOT NULL DEFAULT 0 CHECK (busy_count >= 0),
    updated_seq       {{BIGINT}} NOT NULL,
    FOREIGN KEY (session_id, thread_id, agent_id) REFERENCES agent_sessions (id, thread_id, agent_id),
    UNIQUE (id, thread_id),
    UNIQUE (id, workspace_id),
    UNIQUE (id, claim_id, workspace_id),
    CHECK (state <> 'requested' OR (claim_id IS NULL AND account_id IS NULL AND login_seq = 0 AND fence = 0 AND binding = 0 AND session_gen = 0
        AND claimed_at IS NULL AND preparing_at IS NULL AND launched_at IS NULL AND accepted_at IS NULL AND reaped_at IS NULL)),
    CHECK (state NOT IN ('claimed', 'running') OR (claim_id IS NOT NULL AND claimed_at IS NOT NULL
        AND account_id IS NOT NULL AND login_seq >= 1 AND fence >= 1 AND binding >= 1)),
    CHECK (claim_end = '' OR (state IN ('claimed', 'running') AND reaped_at IS NULL)),
    CHECK (state <> 'claimed' OR accepted_at IS NULL),
    CHECK (state <> 'running' OR accepted_at IS NOT NULL),
    CHECK (preparing_at IS NULL OR claimed_at IS NOT NULL),
    CHECK (launched_at IS NULL OR preparing_at IS NOT NULL),
    CHECK (accepted_at IS NULL OR launched_at IS NOT NULL),
    CHECK (reaped_at IS NULL OR claimed_at IS NOT NULL),
    CHECK ((state IN ('requested', 'claimed', 'running')) = (ended_at IS NULL)),
    CHECK (NOT session_lost OR state IN ('failed', 'not_started')),
    CHECK ((not_before IS NULL) = (busy_reason IS NULL)),
    CHECK (not_before IS NULL OR (state IN ('requested', 'claimed') AND launched_at IS NULL))
);
CREATE INDEX runs_agent ON runs (agent_id, requested_at);
CREATE INDEX runs_clock ON runs (state, claimed_at) WHERE state IN ('claimed', 'running');
CREATE INDEX runs_line ON runs (workspace_id, line);
CREATE UNIQUE INDEX runs_open ON runs (session_id) WHERE state IN ('requested', 'claimed', 'running');
CREATE INDEX runs_session ON runs (session_id, requested_at);
CREATE INDEX runs_thread ON runs (thread_id, requested_at);
CREATE INDEX runs_requested ON runs (workspace_id, requested_at, id) WHERE state = 'requested';
CREATE INDEX runs_unreaped ON runs (binding, workspace_id, id) WHERE claimed_at IS NOT NULL AND reaped_at IS NULL;
CREATE UNIQUE INDEX runs_claim ON runs (claim_id) WHERE claim_id IS NOT NULL;

DROP TABLE chats;
CREATE TABLE chats (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id    {{ID}} NOT NULL UNIQUE,
    thread_kind  TEXT NOT NULL DEFAULT 'chat' CHECK (thread_kind = 'chat'),
    project_id   {{ID}} REFERENCES projects (id),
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
    standing     {{BOOL}} NOT NULL DEFAULT FALSE,
    UNIQUE (workspace_id, number),
    FOREIGN KEY (thread_id, thread_kind, workspace_id) REFERENCES threads (id, kind, workspace_id),
    FOREIGN KEY (thread_id, project_id) REFERENCES threads (id, project_id) DEFERRABLE INITIALLY DEFERRED,
    CHECK (NOT standing OR project_id IS NULL)
);
CREATE INDEX chats_activity ON chats (workspace_id, activity_seq);
CREATE INDEX chats_creator ON chats (workspace_id, created_by);
CREATE INDEX chats_project ON chats (project_id);
CREATE UNIQUE INDEX chats_standing ON chats (workspace_id, created_by, agent_id) WHERE standing AND deleted_at IS NULL;

DROP TABLE decisions;
CREATE TABLE decisions (
    id                     {{ID}} PRIMARY KEY,
    workspace_id           {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id              {{ID}} NOT NULL REFERENCES threads (id),
    kind                   TEXT NOT NULL CHECK (kind IN ('choice', 'approval', 'merge')),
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
    recommended_option_id  {{ID}} REFERENCES decision_options (id) DEFERRABLE INITIALLY DEFERRED,
    picked_option_id       {{ID}} REFERENCES decision_options (id) DEFERRABLE INITIALLY DEFERRED,
    UNIQUE (id, thread_id),
    UNIQUE (id, kind, thread_id),
    UNIQUE (id, kind, thread_id, workspace_id),
    CHECK (kind <> 'merge' OR (action = '' AND action_args IS NULL AND approver_projects IS NULL)),
    CHECK (kind <> 'merge' OR state IN ('open', 'picked', 'not_needed')),
    CHECK (kind <> 'merge' OR state <> 'picked' OR (outcome IS NOT NULL AND outcome IN ('approved', 'declined'))),
    CHECK (kind <> 'merge' OR deleted_at IS NULL)
);
CREATE INDEX decisions_open ON decisions (workspace_id, state);
CREATE INDEX decisions_thread ON decisions (thread_id, rank);

-- The computers' tables, after every column that keyed on runners is gone.
DROP TABLE runner_folders;
DROP TABLE worktrees;
DROP TABLE accounts;
DROP TABLE runners;

-- Keys by workspace for the new tables' composite references: unique
-- indexes, so threads and tasks are not made again.
CREATE UNIQUE INDEX projects_ws ON projects (id, workspace_id);
CREATE UNIQUE INDEX threads_ws ON threads (id, workspace_id);
CREATE UNIQUE INDEX tasks_ws ON tasks (id, workspace_id);

-- The new tables (2.1-2.8). accounts and worktrees are new tables under
-- old names.
-- ===== Install level =====
CREATE TABLE programs (
    program     TEXT PRIMARY KEY CHECK (program IN ('claude', 'codex')),
    found       {{BOOL}} NOT NULL DEFAULT FALSE CHECK (found IN (FALSE, TRUE)),
    version     TEXT NOT NULL DEFAULT '',
    path        TEXT NOT NULL DEFAULT '',
    obs_seq     {{BIGINT}} NOT NULL DEFAULT 0 CHECK (obs_seq >= 0),
    seen_seq    {{BIGINT}} NOT NULL DEFAULT 0 CHECK (seen_seq >= 0),
    checked_at  {{TS}},
    CHECK (seen_seq <= obs_seq),
    CHECK ((seen_seq = 0) = (checked_at IS NULL)),
    CHECK (seen_seq > 0 OR (NOT found AND version = '' AND path = '')),
    CHECK (found OR (version = '' AND path = ''))
);

CREATE TABLE accounts (
    id            {{ID}} PRIMARY KEY,
    kind          TEXT NOT NULL CHECK (kind IN ('host_login')),
    program       TEXT NOT NULL REFERENCES programs (program),
    held_until    {{TS}},
    held_reason   TEXT CHECK (held_reason IN ('usage_limit')),
    limit_streak  {{INT}} NOT NULL DEFAULT 0 CHECK (limit_streak >= 0),
    limit_seq     {{BIGINT}} NOT NULL DEFAULT 0 CHECK (limit_seq >= 0),
    created_at    {{TS}} NOT NULL,
    UNIQUE (id, program),
    CHECK ((held_until IS NULL) = (held_reason IS NULL)),
    CHECK (held_until IS NULL OR limit_streak >= 1)
);

CREATE TABLE host_logins (
    account_id    {{ID}} PRIMARY KEY,
    program       TEXT NOT NULL UNIQUE,
    signed_in     {{BOOL}} NOT NULL DEFAULT FALSE CHECK (signed_in IN (FALSE, TRUE)),
    sign_in       TEXT NOT NULL DEFAULT 'unknown' CHECK (sign_in IN ('subscription', 'api_key', 'unknown')),
    obs_seq       {{BIGINT}} NOT NULL DEFAULT 0 CHECK (obs_seq >= 0),
    signed_seq    {{BIGINT}} NOT NULL DEFAULT 0 CHECK (signed_seq >= 0),
    signed_phase  {{INT}} NOT NULL DEFAULT 0 CHECK (signed_phase IN (0, 1, 2)), -- 0 a probe, 1 a launch's accept, 2 a launch's end
    checked_at    {{TS}},
    FOREIGN KEY (account_id, program) REFERENCES accounts (id, program),
    CHECK (signed_seq <= obs_seq),
    CHECK ((signed_seq = 0) = (checked_at IS NULL)),
    CHECK (signed_seq > 0 OR (NOT signed_in AND sign_in = 'unknown' AND signed_phase = 0))
);

CREATE TABLE agent_settings (
    id          {{INT}} PRIMARY KEY CHECK (id = 1),
    enabled     {{BOOL}} NOT NULL CHECK (enabled IN (FALSE, TRUE)),
    parallel    {{INT}} NOT NULL DEFAULT 2 CHECK (parallel BETWEEN 1 AND 16),
    paused      {{BOOL}} NOT NULL DEFAULT FALSE CHECK (paused IN (FALSE, TRUE)),
    updated_at  {{TS}} NOT NULL,
    updated_by  {{ID}} REFERENCES users (id)
);

CREATE TABLE agent_hold (
    id         {{INT}} PRIMARY KEY CHECK (id = 1),
    host_id    {{ID}},                              -- the machine whose <data>/agents/ runs the agents; NULL: never taken
    fence      {{BIGINT}} NOT NULL DEFAULT 0 CHECK (fence >= 0),     -- + 1 at every take
    binding    {{BIGINT}} NOT NULL DEFAULT 0 CHECK (binding >= 0),   -- + 1 at every rebind and every restore
    taken_at   {{TS}},
    bound_at   {{TS}},                              -- the last rebind or restore: nothing is admitted for 30 s after it; 0: the install's first binding, no quiet
    opened_fence {{BIGINT}} NOT NULL DEFAULT 0 CHECK (opened_fence <= fence), -- the fence whose holder ended its recovery pass; another: the pass still runs
    CHECK ((host_id IS NULL) = (fence = 0)),
    CHECK (host_id IS NULL OR binding >= 1),            -- the binding advances with no host too (a restore, H14)
    CHECK ((host_id IS NULL) = (taken_at IS NULL)),
    CHECK ((host_id IS NULL) = (bound_at IS NULL))
);

CREATE TABLE quarantines (
    id          {{ID}} PRIMARY KEY,
    binding     {{BIGINT}} NOT NULL CHECK (binding >= 1),   -- the binding whose <data>/agents/groups/ holds the record
    record      TEXT NOT NULL,                     -- the group record's name under <data>/agents/groups/
    words       TEXT NOT NULL,
    everything  {{BOOL}} NOT NULL DEFAULT FALSE CHECK (everything IN (FALSE, TRUE)),   -- an unreadable record: all of <data>/agents/
    since       {{TS}} NOT NULL,
    cleared_at  {{TS}},
    cleared_why TEXT CHECK (cleared_why IN ('cleared', 'gone')),   -- cleared: a person's request, proven by the .hold try; gone: found free by a later reap
    cleared_by  {{ID}} REFERENCES users (id),
    CHECK ((cleared_at IS NULL) = (cleared_why IS NULL)),
    CHECK ((cleared_why = 'cleared') = (cleared_by IS NOT NULL))
);
CREATE UNIQUE INDEX quarantines_record ON quarantines (binding, record) WHERE cleared_at IS NULL;

CREATE TABLE quarantine_places (
    quarantine_id {{ID}} NOT NULL REFERENCES quarantines (id),
    n             {{INT}} NOT NULL CHECK (n >= 1),
    path          TEXT NOT NULL CHECK (path <> ''),
    source_id     {{ID}},                          -- values, no keys: a place may be any workspace's
    worktree_id   {{ID}},
    run_id        {{ID}},
    PRIMARY KEY (quarantine_id, n)
);
CREATE INDEX quarantine_places_source ON quarantine_places (source_id) WHERE source_id IS NOT NULL;
CREATE INDEX quarantine_places_tree ON quarantine_places (worktree_id) WHERE worktree_id IS NOT NULL;

CREATE TABLE host_requests (
    id           {{ID}} PRIMARY KEY,
    kind         TEXT NOT NULL CHECK (kind IN ('source_set', 'source_clear', 'source_repin', 'probe', 'quarantine_clear',
                     'leftovers', 'tree_inspect', 'op_close', 'chat_folder_remove')),
    args         {{JSON}} NOT NULL,
    asked_by     {{ID}} REFERENCES users (id),       -- NULL: the purge's chat_folder_remove (H28)
    workspace_id {{ID}} REFERENCES workspaces (id),
    project_id   {{ID}},
    binding      {{BIGINT}} NOT NULL CHECK (binding >= 1),   -- the binding it was asked under; another binding's is dead
    state        TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'done', 'refused')),
    reason       TEXT NOT NULL DEFAULT '' CHECK (reason IN ('', 'interrupted', 'in_use', 'source_changed', 'not_found',
                     'still_held', 'not_allowed', 'busy', 'bad_args', 'unreadable', 'path_taken')),
    taken_fence  {{BIGINT}} NOT NULL DEFAULT 0 CHECK (taken_fence >= 0),
    answer       {{JSON}},
    asked_at     {{TS}} NOT NULL,
    taken_at     {{TS}},
    answered_at  {{TS}},
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id),
    CHECK ((kind IN ('source_set', 'source_clear', 'source_repin')) = (project_id IS NOT NULL)),
    CHECK ((kind IN ('source_set', 'source_clear', 'source_repin', 'tree_inspect', 'op_close')) = (workspace_id IS NOT NULL)),
    CHECK ((asked_by IS NULL) = (kind = 'chat_folder_remove')),
    CHECK ((taken_fence = 0) = (taken_at IS NULL)),
    CHECK ((state = 'open') = (answered_at IS NULL)),
    CHECK (state = 'open' OR taken_fence >= 1),
    CHECK ((state = 'refused') = (reason <> '')),
    CHECK (state <> 'done' OR answer IS NOT NULL)
);
CREATE UNIQUE INDEX host_requests_source ON host_requests (project_id, binding) WHERE state = 'open' AND project_id IS NOT NULL;
CREATE INDEX host_requests_open ON host_requests (binding, asked_at) WHERE state = 'open';

-- ===== Per workspace =====
CREATE TABLE project_sources (
    id              {{ID}} PRIMARY KEY,
    workspace_id    {{ID}} NOT NULL REFERENCES workspaces (id),
    project_id      {{ID}} NOT NULL,
    path            TEXT NOT NULL CHECK (path <> ''),
    mode            TEXT NOT NULL CHECK (mode IN ('worktree', 'in_place')),
    base            TEXT,
    merge_policy    TEXT CHECK (merge_policy IN ('auto', 'ask')),
    push_policy     TEXT CHECK (push_policy IN ('after_merge', 'never')),
    rev             {{INT}} NOT NULL DEFAULT 1 CHECK (rev >= 1),
    state           TEXT NOT NULL DEFAULT 'unchecked' CHECK (state IN ('unchecked', 'ready', 'missing', 'not_a_folder',
                        'not_a_repository', 'not_top', 'base_missing', 'unreadable', 'unknown', 'inside_data',
                        'changed', 'conflict')),
    state_words     TEXT NOT NULL DEFAULT '',
    canonical       TEXT NOT NULL DEFAULT '',
    common_dir      TEXT NOT NULL DEFAULT '',
    base_ref        TEXT NOT NULL DEFAULT '',
    identity        TEXT NOT NULL DEFAULT '',        -- the folder's dev:ino, pinned at the first ready check, never rewritten
    common_id       TEXT NOT NULL DEFAULT '',        -- the repository's (common dir's) dev:ino, pinned with identity
    checked_binding {{BIGINT}} NOT NULL DEFAULT 0 CHECK (checked_binding >= 0),   -- another binding's check reads unchecked
    asked_seq       {{BIGINT}} NOT NULL DEFAULT 0 CHECK (asked_seq >= 0),      -- a person's "check again"
    obs_seq         {{BIGINT}} NOT NULL DEFAULT 0 CHECK (obs_seq >= 0),        -- observations begun by the holder
    seen_seq        {{BIGINT}} NOT NULL DEFAULT 0 CHECK (seen_seq >= 0),       -- the observation the state is from
    answered_seq    {{BIGINT}} NOT NULL DEFAULT 0 CHECK (answered_seq >= 0),   -- the asked_seq that observation began after
    conflict_with   {{ID}},
    checked_at      {{TS}},
    set_by          {{ID}} NOT NULL REFERENCES users (id),
    set_at          {{TS}} NOT NULL,
    retired_at      {{TS}},
    retired_by      {{ID}} REFERENCES users (id),
    retired_why     TEXT CHECK (retired_why IN ('moved', 'cleared', 'repinned')),
    updated_seq     {{BIGINT}} NOT NULL,
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id),
    UNIQUE (id, workspace_id),
    UNIQUE (id, project_id, workspace_id),
    CHECK ((mode = 'worktree') = (base IS NOT NULL)),
    CHECK ((mode = 'worktree') = (merge_policy IS NOT NULL)),
    CHECK ((mode = 'worktree') = (push_policy IS NOT NULL)),
    CHECK ((retired_at IS NULL) = (retired_why IS NULL)),
    CHECK ((retired_at IS NULL) = (retired_by IS NULL)),
    CHECK ((state = 'unchecked') = (checked_at IS NULL)),
    CHECK ((state = 'unchecked') = (checked_binding = 0)),
    CHECK ((state = 'conflict') = (conflict_with IS NOT NULL)),
    CHECK (state <> 'ready' OR (canonical <> '' AND identity <> '')),
    CHECK (state <> 'ready' OR mode <> 'worktree' OR (common_dir <> '' AND common_id <> '' AND base_ref <> '')),
    CHECK (state <> 'changed' OR identity <> ''),
    CHECK (identity <> '' OR common_id = ''),
    CHECK (seen_seq <= obs_seq),
    CHECK (answered_seq <= asked_seq)
);
CREATE UNIQUE INDEX project_sources_live ON project_sources (project_id) WHERE retired_at IS NULL;
-- a trashed workspace keeps its paths
CREATE UNIQUE INDEX project_sources_path ON project_sources (path) WHERE retired_at IS NULL;
CREATE INDEX project_sources_checked ON project_sources (canonical) WHERE retired_at IS NULL;
CREATE INDEX project_sources_common ON project_sources (common_id) WHERE retired_at IS NULL AND common_id <> '';

CREATE TABLE worktrees (
    id               {{ID}} PRIMARY KEY,
    workspace_id     {{ID}} NOT NULL,
    project_id       {{ID}} NOT NULL,
    source_id        {{ID}} NOT NULL,
    source_rev       {{INT}} NOT NULL CHECK (source_rev >= 1),
    binding          {{BIGINT}} NOT NULL CHECK (binding >= 1),
    task_id          {{ID}},                     -- NULL once the task is purged (ended trees only)
    generation       {{INT}} NOT NULL CHECK (generation >= 1),
    slot             {{INT}} NOT NULL DEFAULT 1 CHECK (slot >= 1),   -- its number among its source's live trees, for its life (QUADIT_SLOT)
    agent_id         {{ID}} NOT NULL REFERENCES users (id),
    branch           TEXT NOT NULL CHECK (branch <> ''),
    base             TEXT NOT NULL CHECK (base <> ''),
    base_oid         TEXT NOT NULL DEFAULT '',
    setup            TEXT NOT NULL DEFAULT 'none' CHECK (setup IN ('none', 'running', 'done', 'failed')),
    end_state        TEXT NOT NULL DEFAULT '' CHECK (end_state IN ('', 'merged', 'removed', 'abandoned', 'lost')),   -- '': live
    disk             TEXT NOT NULL DEFAULT 'none' CHECK (disk IN ('none', 'making', 'made', 'gone', 'unknown')),
    run_head         TEXT NOT NULL DEFAULT '',
    run_head_at      {{TS}},
    seen_head        TEXT NOT NULL DEFAULT '',
    ahead            {{INT}} NOT NULL DEFAULT 0 CHECK (ahead >= 0),
    behind           {{INT}} NOT NULL DEFAULT 0 CHECK (behind >= 0),
    dirty            {{INT}} NOT NULL DEFAULT 0 CHECK (dirty >= 0),
    untracked        {{INT}} NOT NULL DEFAULT 0 CHECK (untracked >= 0),
    bytes            {{BIGINT}} NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    seen_at          {{TS}},
    seen_words       TEXT NOT NULL DEFAULT '',
    created_at       {{TS}} NOT NULL,
    opened_at        {{TS}},                     -- the first making -> made
    ended_at         {{TS}},
    ended_by         {{ID}} REFERENCES users (id),
    end_words        TEXT NOT NULL DEFAULT '',
    updated_seq      {{BIGINT}} NOT NULL,        -- also the row version Observed compares
    FOREIGN KEY (task_id, workspace_id) REFERENCES tasks (id, workspace_id),
    FOREIGN KEY (source_id, project_id, workspace_id) REFERENCES project_sources (id, project_id, workspace_id),
    UNIQUE (id, workspace_id),
    UNIQUE (id, source_id, workspace_id),
    CHECK (disk <> 'making' OR end_state = ''),
    CHECK (end_state <> 'lost' OR disk = 'gone'),
    CHECK (end_state <> 'merged' OR opened_at IS NOT NULL),
    CHECK ((end_state = '') = (ended_at IS NULL)),
    CHECK (end_state <> '' OR task_id IS NOT NULL),
    CHECK ((run_head = '') = (run_head_at IS NULL))
);
CREATE UNIQUE INDEX worktrees_live ON worktrees (task_id) WHERE end_state = '';
CREATE UNIQUE INDEX worktrees_slot ON worktrees (source_id, slot) WHERE end_state = '';
CREATE UNIQUE INDEX worktrees_generation ON worktrees (task_id, generation);
CREATE UNIQUE INDEX worktrees_branch ON worktrees (source_id, branch);
CREATE INDEX worktrees_task ON worktrees (workspace_id, task_id, generation);
CREATE INDEX worktrees_cleanup ON worktrees (source_id) WHERE end_state = 'merged' AND disk IN ('made', 'unknown');

CREATE TABLE run_sources (
    run_id        {{ID}} NOT NULL,
    claim_id      {{ID}} NOT NULL,
    workspace_id  {{ID}} NOT NULL,
    source_id     {{ID}} NOT NULL,
    project_id    {{ID}} NOT NULL,
    rev           {{INT}} NOT NULL CHECK (rev >= 1),
    role          TEXT NOT NULL CHECK (role IN ('own', 'attached')),
    worktree_id   {{ID}},
    PRIMARY KEY (run_id, source_id),
    FOREIGN KEY (run_id, claim_id, workspace_id) REFERENCES runs (id, claim_id, workspace_id),
    FOREIGN KEY (source_id, project_id, workspace_id) REFERENCES project_sources (id, project_id, workspace_id),
    FOREIGN KEY (worktree_id, source_id, workspace_id) REFERENCES worktrees (id, source_id, workspace_id),
    CHECK (role = 'own' OR worktree_id IS NULL)
);
CREATE UNIQUE INDEX run_sources_own ON run_sources (run_id) WHERE role = 'own';
CREATE INDEX run_sources_source ON run_sources (source_id);
CREATE INDEX run_sources_worktree ON run_sources (worktree_id) WHERE worktree_id IS NOT NULL;
-- ===== Operations =====
CREATE TABLE operations (
    id               {{ID}} PRIMARY KEY,
    workspace_id     {{ID}} NOT NULL REFERENCES workspaces (id),
    kind             TEXT NOT NULL CHECK (kind IN ('merge', 'remove')),
    origin           TEXT NOT NULL CHECK (origin IN ('run', 'approval', 'person', 'system')),
    source_id        {{ID}} NOT NULL,
    worktree_id      {{ID}} NOT NULL,
    task_id          {{ID}},                     -- a value, no key: NULL once the task is purged
    binding          {{BIGINT}} NOT NULL CHECK (binding >= 1),
    state            TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed', 'unresolved',
                         'canceled', 'closed')),
    step             TEXT NOT NULL DEFAULT '',
    steps            {{INT}} NOT NULL DEFAULT 0 CHECK (steps >= 0),
    outcome          TEXT NOT NULL DEFAULT '',
    result           {{JSON}},
    diagnostics      TEXT NOT NULL DEFAULT '',
    asked_by         {{ID}} REFERENCES users (id),
    request_id       {{ID}} NOT NULL,
    intent           TEXT NOT NULL CHECK (length(intent) = 64),
    inventory_id     {{ID}},                     -- a confirming removal: the inventory its person confirmed
    ended_by         {{ID}} REFERENCES users (id),   -- a person's cancel of a queued one, or a person's close
    created_at       {{TS}} NOT NULL,
    started_at       {{TS}},
    ended_at         {{TS}},
    updated_seq      {{BIGINT}} NOT NULL,
    FOREIGN KEY (worktree_id, source_id, workspace_id) REFERENCES worktrees (id, source_id, workspace_id),
     FOREIGN KEY (inventory_id, worktree_id, workspace_id) REFERENCES inventories (id, worktree_id, workspace_id)
         DEFERRABLE INITIALLY DEFERRED,
    UNIQUE (id, workspace_id),
    UNIQUE (id, kind, worktree_id, workspace_id),
    UNIQUE (id, kind, origin, worktree_id, source_id, workspace_id),
    CHECK (kind = 'merge' AND origin IN ('run', 'approval', 'person', 'system') OR kind = 'remove' AND origin IN ('person', 'system')),
    CHECK ((origin = 'system') = (asked_by IS NULL)),
    CHECK ((state IN ('queued', 'running', 'unresolved')) = (ended_at IS NULL)),
    CHECK (state NOT IN ('queued', 'canceled') OR (step = '' AND steps = 0 AND started_at IS NULL)),
    CHECK (state NOT IN ('running', 'done', 'failed', 'unresolved') OR started_at IS NOT NULL),
    CHECK ((step = '') = (steps = 0)),
    CHECK ((kind = 'merge' AND step IN ('', 'checked', 'merging:before', 'merged', 'pushing:before', 'pushed'))
        OR (kind = 'remove' AND step IN ('', 'inspected', 'moving:before', 'moved', 'verified', 'removing:before',
                                         'folder_removed', 'deleting_branch:before', 'branch_deleted'))),
    CHECK ((state = 'closed' OR outcome = 'by_person') = (ended_by IS NOT NULL)),
    CHECK (inventory_id IS NULL OR (kind = 'remove' AND origin = 'person')),
    CHECK (outcome <> 'asked' OR origin = 'run'),
    CHECK (
           (state IN ('queued', 'running', 'unresolved', 'closed') AND outcome = '')
        OR (state = 'done' AND kind = 'merge' AND outcome IN ('merged_pushed', 'merged_not_pushed', 'merged_push_unknown',
               'already_in', 'asked'))
        OR (state = 'done' AND kind = 'remove' AND outcome = 'removed')
        OR (state = 'failed' AND outcome IN ('interrupted', 'out_of_time', 'changed_since', 'source_not_ready', 'source_busy',
               'tree_busy', 'in_use', 'tree_unknown', 'tree_lost'))
        OR (state = 'failed' AND kind = 'merge' AND outcome IN ('merge_aborted', 'tree_missing', 'branch_moved', 'base_missing',
               'checkout_dirty', 'checkout_busy', 'conflict', 'not_done', 'not_handed_off', 'no_reach', 'expired',
               'merge_unresolved', 'range_too_large'))
        OR (state = 'failed' AND kind = 'remove' AND outcome IN ('needs_confirmation', 'digest_changed', 'too_large',
               'unsafe', 'branch_checked_out'))
        OR (state = 'canceled' AND outcome IN ('by_person', 'caller_left', 'run_ended', 'tree_ended', 'workspace_deleted',
               'expired'))
    )
);
CREATE UNIQUE INDEX operations_request ON operations (origin, asked_by, request_id);
CREATE UNIQUE INDEX operations_one_per_tree ON operations (worktree_id) WHERE state IN ('queued', 'running', 'unresolved');
CREATE UNIQUE INDEX operations_confirms ON operations (inventory_id) WHERE inventory_id IS NOT NULL;
CREATE INDEX operations_open ON operations (binding, state, created_at) WHERE state IN ('queued', 'running', 'unresolved');
CREATE INDEX operations_unresolved_merge ON operations (source_id) WHERE kind = 'merge' AND state = 'unresolved';
CREATE INDEX operations_source ON operations (source_id, created_at);
-- A tree's history of operations, as the clean-up scan reads it (S31).
CREATE INDEX operations_tree_history ON operations (worktree_id, kind, origin, created_at);
CREATE INDEX operations_task ON operations (workspace_id, task_id, created_at) WHERE task_id IS NOT NULL;

CREATE TABLE operation_steps (
    operation_id  {{ID}} NOT NULL,
    workspace_id  {{ID}} NOT NULL,
    n             {{INT}} NOT NULL CHECK (n >= 1),
    step          TEXT NOT NULL CHECK (step IN ('checked', 'merging:before', 'merged', 'pushing:before', 'pushed',
                      'inspected', 'moving:before', 'moved', 'verified', 'removing:before', 'folder_removed',
                      'deleting_branch:before', 'branch_deleted')),
    data          {{JSON}},
    at            {{TS}} NOT NULL,
    PRIMARY KEY (operation_id, n),
    FOREIGN KEY (operation_id, workspace_id) REFERENCES operations (id, workspace_id)
);

CREATE TABLE inventories (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL,
    operation_id  {{ID}} NOT NULL UNIQUE,         -- the removal whose inspection wrote it, once
    kind          TEXT NOT NULL DEFAULT 'remove' CHECK (kind = 'remove'),
    worktree_id   {{ID}} NOT NULL,
    binding       {{BIGINT}} NOT NULL CHECK (binding >= 1),
    mode          TEXT NOT NULL CHECK (mode IN ('tree', 'folder', 'admin_dir', 'branch')),   -- what the removal found (runner note §6.3)
    digest        TEXT NOT NULL CHECK (digest LIKE 'sha256:%' AND length(digest) = 71),
    facts         {{JSON}} NOT NULL,              -- commits at risk, refs that disappear, physical identities, branch, counts
    at            {{TS}} NOT NULL,
    FOREIGN KEY (operation_id, kind, worktree_id, workspace_id) REFERENCES operations (id, kind, worktree_id, workspace_id),
    UNIQUE (id, worktree_id, workspace_id)
);

CREATE TABLE operation_merges (
    operation_id    {{ID}} PRIMARY KEY,
    kind            TEXT NOT NULL DEFAULT 'merge' CHECK (kind = 'merge'),
    origin          TEXT NOT NULL CHECK (origin IN ('run', 'approval', 'person', 'system')),
    workspace_id    {{ID}} NOT NULL,
    worktree_id     {{ID}} NOT NULL,
    source_id       {{ID}} NOT NULL,
    source_rev      {{INT}} NOT NULL CHECK (source_rev >= 1),
    branch          TEXT NOT NULL CHECK (branch <> ''),
    head            TEXT NOT NULL CHECK (length(head) IN (40, 64)),
    base            TEXT NOT NULL CHECK (base <> ''),
    may_push        {{BOOL}} NOT NULL CHECK (may_push IN (FALSE, TRUE)),
    ask             {{BOOL}} NOT NULL CHECK (ask IN (FALSE, TRUE)),
    chat_thread_id  {{ID}},                       -- NULL once the chat is purged
    chat_kind       TEXT NOT NULL DEFAULT 'chat' CHECK (chat_kind = 'chat'),
    run_id          {{ID}},
    decision_id     {{ID}} UNIQUE,
    FOREIGN KEY (operation_id, kind, origin, worktree_id, source_id, workspace_id)
        REFERENCES operations (id, kind, origin, worktree_id, source_id, workspace_id),
    FOREIGN KEY (chat_thread_id, chat_kind, workspace_id) REFERENCES threads (id, kind, workspace_id),
    FOREIGN KEY (run_id, chat_thread_id) REFERENCES runs (id, thread_id),
     FOREIGN KEY (decision_id, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push)
         REFERENCES merge_approvals (decision_id, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push)
         DEFERRABLE INITIALLY DEFERRED,
    UNIQUE (operation_id, ask, chat_thread_id, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push),
    CHECK (NOT ask OR origin = 'run'),
    CHECK (chat_thread_id IS NOT NULL OR (run_id IS NULL AND decision_id IS NULL)),
    CHECK (chat_thread_id IS NULL OR origin <> 'run' OR (run_id IS NOT NULL AND decision_id IS NULL)),
    CHECK (chat_thread_id IS NULL OR origin <> 'approval' OR (decision_id IS NOT NULL AND run_id IS NULL)),
    CHECK (origin NOT IN ('person', 'system') OR (chat_thread_id IS NULL AND run_id IS NULL AND decision_id IS NULL))
);
CREATE INDEX operation_merges_run ON operation_merges (run_id) WHERE run_id IS NOT NULL;
CREATE INDEX operation_merges_chat ON operation_merges (chat_thread_id) WHERE chat_thread_id IS NOT NULL;
CREATE INDEX operation_merges_source ON operation_merges (source_id);

CREATE TABLE merge_approvals (
    decision_id       {{ID}} PRIMARY KEY,
    decision_kind     TEXT NOT NULL DEFAULT 'merge' CHECK (decision_kind = 'merge'),
    workspace_id      {{ID}} NOT NULL,
    thread_id         {{ID}} NOT NULL,
    ask_operation_id  {{ID}} NOT NULL UNIQUE,
    ask               {{BOOL}} NOT NULL DEFAULT TRUE CHECK (ask = TRUE),
    worktree_id       {{ID}} NOT NULL,
    source_id         {{ID}} NOT NULL,
    source_rev        {{INT}} NOT NULL,
    branch            TEXT NOT NULL,
    head              TEXT NOT NULL,
    base              TEXT NOT NULL,
    may_push          {{BOOL}} NOT NULL CHECK (may_push IN (FALSE, TRUE)),
    answer            TEXT NOT NULL DEFAULT '' CHECK (answer IN ('', 'queued', 'declined', 'changed_since', 'tree_busy',
                          'expired', 'closed', 'tree_ended', 'gone')),
    answered_at       {{TS}},
    FOREIGN KEY (decision_id, decision_kind, thread_id, workspace_id) REFERENCES decisions (id, kind, thread_id, workspace_id),
    FOREIGN KEY (ask_operation_id, ask, thread_id, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push)
        REFERENCES operation_merges (operation_id, ask, chat_thread_id, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push),
    UNIQUE (decision_id, workspace_id, worktree_id, source_id, source_rev, branch, head, base, may_push),
    CHECK ((answer = '') = (answered_at IS NULL))
);
