// What the agent is told while it works: the messages its person writes
// meanwhile, handed by the engine (seam.Engine.Give) and said to its
// program in the talk of the attempt under way. One goes at a time: what
// is written while the program has not taken the last goes together in the
// next. The engine is told what was taken by the claim's one writer
// (items.go), after the run's accept and before its end; what was not
// waits for the next run.

package runner

import (
	"context"
	"slices"
	"sync"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// messages is a claim's giver of them.
type messages struct {
	c    *claim
	wake chan struct{}

	mu    sync.Mutex
	talk  *liveTalk // the attempt's under way; nil between two
	said  string    // the id of the message said and not taken; "" for none
	items []string  // the inbox items it carries
	taken []string  // items taken, not written yet
	due   string    // a check to say (check); "" for none
}

func newMessages(c *claim) *messages {
	return &messages{c: c, wake: make(chan struct{}, 1)}
}

// kick has the loop look for messages; it never blocks.
func (m *messages) kick() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// loop gives what waits, each time it is kicked, until ctx ends.
func (m *messages) loop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
			m.give()
		}
	}
}

// give asks the engine for what waits and says it to the program, when it
// can be told: its run accepted, an attempt under way, and the last
// message taken.
func (m *messages) give() {
	c := m.c
	c.mu.Lock()
	accepted := c.acceptDone
	c.mu.Unlock()
	m.mu.Lock()
	talk, free, due := m.talk, m.said == "", m.due
	m.due = ""
	m.mu.Unlock()
	if !accepted || talk == nil || !free || c.stopped() {
		return
	}
	if due != "" && m.say(talk, agent.Message{ID: id.New(), Text: due, Check: true}, nil) {
		return // what waits goes once it is taken
	}
	items, err := c.r.eng.Give(c.ref)
	if err != nil {
		if _, refused := seam.AsRefused(err); !refused && !c.r.fenced(err) {
			c.log.Line("messages", "what waits could not be read: "+c.masked(err.Error())) // the next round asks again
		}
		return
	}
	if len(items) == 0 {
		return
	}
	msg := agent.Message{ID: id.New(), Text: c.masked(buildMessage(c.key, c.g.AskedBy, items, nonce()))}
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	if m.say(talk, msg, ids) {
		c.log.Line("messages", "said to the program: "+msg.ID)
		return
	}
	c.log.Line("messages", "came as its work ended: left for the next run")
}

// say says msg, which carries items, to talk's program, and whether it can
// still hear.
func (m *messages) say(talk *liveTalk, msg agent.Message, items []string) bool {
	m.mu.Lock()
	m.said, m.items = msg.ID, items // before it is said: the program may take it at once
	m.mu.Unlock()
	if talk.Say(msg) {
		return true
	}
	m.mu.Lock()
	m.said, m.items = "", nil
	m.mu.Unlock()
	return false
}

// took keeps that the program took the message of id, to be written; false
// for one not said.
func (m *messages) took(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == "" || m.said != id {
		return false
	}
	m.taken = append(m.taken, m.items...)
	if len(m.items) == 0 {
		m.kick() // a check: nothing of it is written, and what came meanwhile waits
	}
	m.said, m.items = "", nil
	return true
}

// check has text said to the program as Quadit's own (agent.Message.Check),
// by the one that says a person's messages, so that the two never cross;
// not when one of those is on its way already, which asks as much. It does
// not say whether the program heard.
func (m *messages) check(text string) {
	m.mu.Lock()
	m.due = text
	m.mu.Unlock()
	m.kick()
}

// toWrite are the items taken and not written.
func (m *messages) toWrite() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clip(m.taken)
}

// written says the first n of them were written; more may wait since.
func (m *messages) written(n int) {
	m.mu.Lock()
	m.taken = m.taken[n:]
	m.mu.Unlock()
	m.kick()
}

// talkWith is an attempt's talk, which the messages go to until talkEnded.
func (m *messages) talkWith(t agent.Talk) *liveTalk {
	live := &liveTalk{talk: t}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.talk = live
	return live
}

// talkEnded says the attempt's talk is over: a message said and not taken
// never will be.
func (m *messages) talkEnded() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.talk, m.said, m.items, m.due = nil, "", nil, ""
}

// liveTalk is an attempt's talk as two speak to it: what reads the
// program's lines, and what gives it messages.
type liveTalk struct {
	mu    sync.Mutex
	talk  agent.Talk
	ended bool
}

func (l *liveTalk) Begin(prompt agent.Message) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.talk.Begin(prompt)
}

func (l *liveTalk) Line(line []byte) []agent.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.talk.Line(line)
}

func (l *liveTalk) Lost() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.talk.Lost()
}

func (l *liveTalk) Say(m agent.Message) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.ended && l.talk.Say(m)
}

func (l *liveTalk) End(exit int, stderr []byte) agent.Outcome {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ended = true
	return l.talk.End(exit, stderr)
}
