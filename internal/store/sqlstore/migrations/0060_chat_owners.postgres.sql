-- A chat belongs to one project or to one person, and each has one main
-- chat. The person who started a chat of no project becomes its owner, by
-- a change of the column rather than an UPDATE, so UpgradeLoaded skips it
-- on a restore (backup's load gives an older archive's rows their owner).
-- The upgrade is refused before this when an owner has more than one chat
-- or a chat is in the trash, so every chat here is its owner's main one.
DROP INDEX chats_standing;
DROP INDEX chats_creator;
DROP INDEX chats_project;
ALTER TABLE chats RENAME COLUMN created_by TO person_id;
ALTER TABLE chats ALTER COLUMN person_id DROP NOT NULL;
ALTER TABLE chats ALTER COLUMN person_id TYPE {{ID}} USING CASE WHEN project_id IS NULL THEN person_id END;
ALTER TABLE chats ALTER COLUMN agent_id DROP NOT NULL;
ALTER TABLE chats ADD COLUMN main {{BOOL}} NOT NULL DEFAULT TRUE;
ALTER TABLE chats ALTER COLUMN main DROP DEFAULT;
ALTER TABLE chats ADD COLUMN context_from_seq {{BIGINT}} NOT NULL DEFAULT 0 CHECK (context_from_seq >= 0);
ALTER TABLE chats DROP COLUMN standing, DROP COLUMN title, DROP COLUMN extras,
    DROP COLUMN archived_at, DROP COLUMN deleted_at, DROP COLUMN deleted_by;
ALTER TABLE chats ADD CONSTRAINT chats_one_owner CHECK ((project_id IS NULL) <> (person_id IS NULL));
