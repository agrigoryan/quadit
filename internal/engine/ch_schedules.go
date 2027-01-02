// schedule.*: schedules (core.Schedule) are made, changed, paused, run now
// and deleted here; schedules.go posts what they say. A schedule speaks as
// its person, so only that person, or an agent in a run for them, makes it
// and says what it posts and when; an admin may pause or delete it.

package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("schedule.create", core.RoleMember, scheduleCreate)
	register("schedule.update", core.RoleMember, scheduleUpdate)
	register("schedule.run", core.RoleMember, scheduleRun)
	register("schedule.delete", core.RoleMember, scheduleDelete)
}

// schedulesMost is how many schedules one chat holds.
const schedulesMost = 50

type scheduleCreateArgs struct {
	ID     string       `json:"id"`
	Chat   string       `json:"chat" quadit:"required"`
	Body   string       `json:"body" quadit:"required,handler"`
	Timing *core.Timing `json:"timing" quadit:"required"`
	// Program, Model and Effort are what its messages are answered with; as the
	// chat's other replies when left out.
	Program string `json:"program"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
}

// scheduleCreate adds a schedule to a chat, for the person who makes it or
// whose run does. A run nobody asked for by their own words (schedules
// started it, or news of a task handed off) makes none: schedules would
// make schedules, with nobody there.
func scheduleCreate(c *cx, a scheduleCreateArgs) error {
	personID, err := c.speaksFor()
	if err != nil {
		return err
	}
	ch, err := c.chat("chat", a.Chat)
	if err != nil {
		return err
	}
	if err := c.mayWriteIn(ch.ProjectID); err != nil {
		return err
	}
	if _, asked, err := c.startedBy(); err != nil {
		return err
	} else if !asked {
		return forbidden("no person's words started this run: a run a schedule started may change or stop that schedule, and makes no other; say in your reply what you would schedule")
	}
	n, err := c.tx.Count(c.ctx, "schedules", store.Eq("chat_id", ch.ID), store.Live)
	if err != nil {
		return err
	}
	if n >= schedulesMost {
		return conflictErr("%s has %d schedules, the most a chat holds: delete one first", ch.Key(), schedulesMost)
	}
	sid, err := c.claimID("id", "schedule", a.ID)
	if err != nil {
		return err
	}
	s := core.Schedule{ID: sid, WorkspaceID: c.ws, ChatID: ch.ID, PersonID: personID, CreatedBy: c.actor.UserID, CreatedAt: c.at}
	if s.Body, err = scheduleBody(a.Body); err != nil {
		return err
	}
	if s.Timing, err = c.timingFor(personID, *a.Timing); err != nil {
		return err
	}
	if s.NextAt, err = c.firstTime(s.Timing); err != nil {
		return err
	}
	own, err := c.chatProgram(ch)
	if err != nil {
		return err
	}
	with, err := c.choose(own, core.ModelChoice{}, saidChoice{&a.Program, &a.Model, &a.Effort})
	if err != nil {
		return err
	}
	s.Program, s.Model, s.Effort = with.Program, with.Model, with.Effort
	seq := c.tx.NextSeq()
	s.UpdatedSeq = seq
	if err := c.tx.Insert(c.ctx, s); err != nil {
		return alreadyInUse(err, "id", sid)
	}
	return c.created(seq, "schedule", s.ID, inChat(ch), s)
}

type scheduleUpdateArgs struct {
	ID     string       `json:"id" quadit:"required"`
	Body   Opt[string]  `json:"body"`
	Timing *core.Timing `json:"timing"`
	// Program, Model and Effort are what its messages are answered with; null or
	// default for as the chat's other replies.
	Program Opt[string] `json:"program"`
	Model   Opt[string] `json:"model"`
	Effort  Opt[string] `json:"effort"`
	Paused  Opt[bool]   `json:"paused"`
}

// scheduleUpdate changes what is given of a schedule. One resumed, or
// given new times, goes on from now: what it missed meanwhile is not
// posted.
func scheduleUpdate(c *cx, a scheduleUpdateArgs) error {
	words := a.Body.Set || a.Timing != nil || a.Program.Set || a.Model.Set || a.Effort.Set
	s, ch, err := c.scheduleToChange(a.ID, words)
	if err != nil {
		return err
	}
	p := newPatch()
	if a.Body.Set {
		body, err := scheduleBody(a.Body.V)
		if err != nil {
			return err
		}
		p.put("body", s.Body, body)
	}
	timing := s.Timing
	if a.Timing != nil {
		if timing, err = c.timingFor(s.PersonID, *a.Timing); err != nil {
			return err
		}
		p.put("timing", s.Timing, timing)
	}
	own, err := c.chatProgram(ch)
	if err != nil {
		return err
	}
	with, err := c.choose(own, s.Chosen(), saidChoice{ifSaid(a.Program), ifSaid(a.Model), ifSaid(a.Effort)})
	if err != nil {
		return err
	}
	p.put("program", s.Program, with.Program)
	p.put("model", s.Model, with.Model)
	p.put("effort", s.Effort, with.Effort)
	paused := s.PausedAt != 0
	if a.Paused.Set {
		paused = a.Paused.V
	}
	_, retimed := p.set["timing"]
	switch {
	case paused && s.PausedAt == 0:
		p.put("paused_at", int64(0), c.at)
		p.put("next_at", s.NextAt, int64(0))
	case !paused && (s.PausedAt != 0 || retimed):
		next, err := c.firstTime(timing)
		if err != nil {
			return err
		}
		p.put("paused_at", s.PausedAt, int64(0))
		p.put("paused_for", s.PausedFor, "")
		p.put("failures", s.Failures, 0)
		p.put("next_at", s.NextAt, next)
	}
	return c.save(p, scheduleRow(s, ch))
}

// scheduleRun posts a schedule's message now, its times left as they are;
// one of a single time is done with it, and goes.
func scheduleRun(c *cx, a idArgs) error {
	if c.run != nil {
		return forbidden("an agent does not run a schedule: do what it says instead")
	}
	s, ch, err := c.scheduleToChange(a.ID, true)
	if err != nil {
		return err
	}
	p := newPatch()
	if asked, err := c.ask(s, ch, p); err != nil {
		return err
	} else if !asked {
		return conflictErr("its last message is still waiting or being answered in %s", ch.Key())
	}
	if s.Timing.Kind == core.TimingOnce {
		return c.trash(scheduleRow(s, ch))
	}
	return c.save(p, scheduleRow(s, ch))
}

func scheduleDelete(c *cx, a idArgs) error {
	s, ch, err := c.scheduleToChange(a.ID, false)
	if err != nil {
		return err
	}
	return c.trash(scheduleRow(s, ch))
}

func scheduleRow(s core.Schedule, ch core.Chat) target {
	return target{table: "schedules", entity: "schedule", id: s.ID, place: inChat(ch)}
}

// speaksFor is the person whose words a schedule made or changed here
// posts: the one who changes it, or whom their agent's run in a chat is for.
func (c *cx) speaksFor() (string, error) {
	switch {
	case c.run != nil:
		w, err := c.work(c.run.ThreadID)
		if err != nil {
			return "", err
		}
		if !w.IsChat() {
			return "", forbidden("%s is a chat's run to make: this run is a task's", c.change.Type)
		}
		return c.run.AskedBy, nil
	case c.actor.Kind == core.KindAgent:
		return "", forbidden("an agent makes %s only in a run, for the person who asked it", c.change.Type)
	}
	return c.actor.UserID, nil
}

// scheduleToChange loads a schedule and its chat for a change to it: of its
// words (what it posts and when), its person's alone; to stop it or start
// it again, an admin's too. In a run no person's words started, it is one
// of the schedules that did.
func (c *cx) scheduleToChange(ref string, words bool) (core.Schedule, core.Chat, error) {
	personID, err := c.speaksFor()
	if err != nil {
		return core.Schedule{}, core.Chat{}, err
	}
	s, err := loadLive[core.Schedule](c, "schedule", "id", ref)
	if err != nil {
		return s, core.Chat{}, err
	}
	var ch core.Chat
	if err := c.tx.Get(c.ctx, &ch, store.Eq("id", s.ChatID)); err != nil {
		return s, ch, err
	}
	if !c.reachesChat(ch) {
		e := notFound("schedule", ref)
		e.Field = "id"
		return s, ch, e
	}
	if err := c.mayWriteIn(ch.ProjectID); err != nil {
		return s, ch, err
	}
	if personID != s.PersonID && (words || c.run != nil || !c.actor.Role.AtLeast(core.RoleAdmin)) {
		return s, ch, forbidden("this schedule posts as another person: only they change it, and an admin may pause or delete it")
	}
	own, asked, err := c.startedBy()
	if err != nil {
		return s, ch, err
	}
	if !asked && !slices.Contains(own, s.ID) {
		return s, ch, forbidden("no person's words started this run: it may change or stop only a schedule that started it")
	}
	return s, ch, nil
}

// startedBy is schedulesOf the change's run; outside a run, a person asks.
func (c *cx) startedBy() (ids []string, asked bool, err error) {
	if c.run == nil {
		return nil, true, nil
	}
	return c.reads().schedulesOf(*c.run)
}

// chatProgram is the program ch's replies are made with: a schedule in it
// that chooses none is answered with that one.
func (c *cx) chatProgram(ch core.Chat) (string, error) {
	if ch.Program != "" {
		return ch.Program, nil
	}
	return c.programOf(ch.AgentID)
}

// scheduleBody is the text of a schedule's message.
func scheduleBody(body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return "", invalid("body", "a schedule needs the message it posts")
	}
	return body, nil
}

// timingFor checks a timing given for personID's schedule. One that names
// no time zone is on the clocks of theirs.
func (c *cx) timingFor(personID string, t core.Timing) (core.Timing, error) {
	if t.Zone == "" && t.Kind != core.TimingEvery {
		var u core.User
		if _, err := store.Find(c.ctx, c.tx, &u, store.Eq("id", personID)); err != nil {
			return t, err
		}
		if t.Zone = u.Timezone; t.Zone == "" {
			return t, invalid("timing.zone", "say the time zone, such as Europe/Berlin: the person's profile names none")
		}
	}
	return checkTiming(t)
}

// firstTime is when a schedule that starts now, or again, posts first.
func (c *cx) firstTime(t core.Timing) (int64, error) {
	now := time.UnixMilli(c.at)
	next, err := nextTime(t, now, now)
	if err != nil {
		return 0, err
	}
	if next.IsZero() {
		return 0, invalid("timing.date", "that time has passed: give one ahead")
	}
	return next.UnixMilli(), nil
}
