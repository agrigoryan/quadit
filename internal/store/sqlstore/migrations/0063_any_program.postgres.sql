-- Which programs there are is the code's list alone (core.Programs), so
-- that one more needs no upgrade.
ALTER TABLE programs DROP CONSTRAINT programs_program_check;
ALTER TABLE programs ADD CONSTRAINT programs_program_check CHECK (program <> '');
