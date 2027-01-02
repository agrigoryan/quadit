-- How much of the plan behind a host's sign-in is used, as its program told
-- it last (plan_limits, at plan_read_at); when it was last asked, whether or
-- not it told (plan_asked_at); and when somebody last looked at numbers no
-- longer fresh (plan_wanted_at): later than it was asked, it is to be asked.
ALTER TABLE host_logins ADD COLUMN plan_limits {{JSON}};
ALTER TABLE host_logins ADD COLUMN plan_read_at {{TS}};
ALTER TABLE host_logins ADD COLUMN plan_asked_at {{TS}};
ALTER TABLE host_logins ADD COLUMN plan_wanted_at {{TS}};
