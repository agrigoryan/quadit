-- What an operation may be asked by, the steps it writes and how it ends are
-- its action's (engine.actionKinds), and hold before each write: a new kind
-- of operation no longer changes these tables, which keep what holds of an
-- operation of any kind.
ALTER TABLE operations DROP CONSTRAINT operations_kind_check;
ALTER TABLE operations ADD CONSTRAINT operations_kind_check CHECK (kind <> '');
-- A kind's origins, its steps and its outcomes, as 0052 left them unnamed.
ALTER TABLE operations DROP CONSTRAINT operations_check;
ALTER TABLE operations DROP CONSTRAINT operations_check6;
ALTER TABLE operations DROP CONSTRAINT operations_check10;
ALTER TABLE operations ADD CONSTRAINT operations_outcome_check CHECK (
       (state IN ('queued', 'running', 'unresolved', 'closed') AND outcome = '')
    OR (state IN ('done', 'failed') AND outcome <> '')
    OR (state = 'canceled' AND outcome IN ('by_person', 'caller_left', 'run_ended', 'tree_ended', 'workspace_deleted', 'expired'))
);
ALTER TABLE operation_steps DROP CONSTRAINT operation_steps_step_check;
ALTER TABLE operation_steps ADD CONSTRAINT operation_steps_step_check CHECK (step <> '');
