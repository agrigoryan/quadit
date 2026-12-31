-- The models an agent program offers, with the reasoning levels each takes,
-- as the program itself lists them.
ALTER TABLE programs ADD COLUMN models {{JSON}};
