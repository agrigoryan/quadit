-- What an epic must deliver, agreed with a person before agents start on it
-- (core.Goal); and which of its promises each task keeps, by number.
ALTER TABLE epics ADD COLUMN goal {{JSON}};
ALTER TABLE tasks ADD COLUMN promises {{JSON}};
