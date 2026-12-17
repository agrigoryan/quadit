-- A run a person asked again (run.retry) names the run it asks again:
-- its line on the task says so, and its prompt tells the agent.
ALTER TABLE runs ADD COLUMN retry_of {{ID}};
