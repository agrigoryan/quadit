-- Allow sign_in, a program's own sign-in started for a person, as a request to the host.
ALTER TABLE host_requests DROP CONSTRAINT host_requests_kind_check;
ALTER TABLE host_requests ADD CONSTRAINT host_requests_kind_check CHECK (kind IN ('source_set', 'source_clear', 'source_repin', 'probe',
    'quarantine_clear', 'leftovers', 'tree_inspect', 'op_close', 'chat_folder_remove', 'sign_in'));
