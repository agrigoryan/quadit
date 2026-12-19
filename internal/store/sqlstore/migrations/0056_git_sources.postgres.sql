-- Allow unpushed_work as a host_requests refusal reason (Phase 5C, E46).
ALTER TABLE host_requests DROP CONSTRAINT host_requests_reason_check;
ALTER TABLE host_requests ADD CONSTRAINT host_requests_reason_check CHECK (reason IN ('', 'interrupted', 'in_use', 'source_changed', 'not_found',
    'still_held', 'not_allowed', 'busy', 'bad_args', 'unreadable', 'path_taken', 'outside_roots', 'unpushed_work'));
