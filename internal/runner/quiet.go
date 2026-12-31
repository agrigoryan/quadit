// An agent gone quiet: nothing came of it for a while, as when a command
// it waits for hangs, on this computer or another, and it is told only once
// that ends. A build or a test may be as silent, so the time alone says
// nothing: the agent is asked to look, and either waits on or stops what
// hangs. One that does not even answer is told to its person
// (seam.Engine.Quiet), who may stop it. Nothing here stops a run; the idle
// watchdog's limits (attempt.go) stay behind it.

package runner

import (
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
)

// quietTimes are when an agent gone quiet is asked to look, in time awake.
type quietTimes struct {
	first  time.Duration // quiet for this long, it is asked; twice as long before each next time
	most   time.Duration // the longest between two
	answer time.Duration // asked, it has this long to answer before its person is told
	worked time.Duration // it did more than answer when it was heard from this long after: the next silence is a new one
}

var defaultQuiet = quietTimes{first: 15 * time.Minute, most: 2 * time.Hour, answer: 10 * time.Minute, worked: 5 * time.Minute}

// sign is a sign of life of the agent's: which one, and when, in time awake
// and in unix ms.
type sign struct {
	n     int
	awake time.Duration
	at    int64
}

// signNow is one that comes now; c.mu held.
func (c *claim) signNow() sign {
	return sign{n: c.sign.n + 1, awake: c.r.d.Clock.Awake(), at: c.r.d.Clock.Now().UnixMilli()}
}

// isSign is whether an event is the agent's own doing. What a program says
// by itself is not: its session, its counts, that it passed a message on,
// that it compacts, what works beside it.
func isSign(ev agent.Event) bool {
	switch ev.(type) {
	case agent.SessionSaid, agent.Compacted, agent.Background, agent.MessageTaken, agent.UsageSaid, agent.LimitNear, agent.Noticed, agent.UnreadableLine:
		return false
	}
	return true
}

// quietUnknown is a claim's quietSent when what is written is not known.
const quietUnknown = -1

// quietWatch is an attempt's: its watchdog looks at each tick, and it is
// over with the attempt.
type quietWatch struct {
	c       *claim
	asked   bool          // and not answered yet
	askedAt time.Duration // when it was last asked, in time awake
	before  int           // its last sign by then (sign.n)
	times   int           // how often it was asked in this silence
}

// look asks the agent once it is quiet for long, and tells when it does not
// answer. printed is when its program last printed anything.
func (q *quietWatch) look(printed time.Duration) {
	c, t := q.c, q.c.r.t.quiet
	c.mu.Lock()
	last, working := c.sign, c.acceptDone
	c.mu.Unlock()
	now := c.r.d.Clock.Awake()
	if q.asked {
		switch {
		case last.n != q.before:
			q.asked = false
			q.waits(true)
			q.tell(0)
		case now-q.askedAt >= t.answer:
			q.tell(last.at)
		}
		return
	}
	if q.times > 0 && last.awake-q.askedAt >= t.worked {
		q.times = 0
		q.waits(false)
	}
	silent := now - max(last.awake, printed)
	if !working || c.stopped() || silent < min(t.first<<min(q.times, 8), t.most) {
		return
	}
	q.asked, q.askedAt, q.before = true, now, last.n
	q.times++
	c.log.Line("quiet", "nothing for "+silent.String()+": the agent is asked to look")
	c.messages.check(quietPrompt(c.key, c.g.AskedBy, silent))
}

// waits says whether the agent answered in this silence (claim.waitsOn).
func (q *quietWatch) waits(on bool) {
	q.c.mu.Lock()
	q.c.waitsOn = on
	q.c.mu.Unlock()
}

// over takes back what was told: the attempt ended.
func (q *quietWatch) over() {
	q.waits(false)
	q.tell(0)
}

// tell has the claim's writer write since when the agent is quiet, 0 for
// not.
func (q *quietWatch) tell(since int64) {
	c := q.c
	c.mu.Lock()
	changed := c.quietSince != since
	c.quietSince = since
	c.mu.Unlock()
	if changed {
		c.writer.kick()
	}
}

// quietPrompt is what an agent quiet for silent is asked.
func quietPrompt(key, asker string, silent time.Duration) string {
	return strings.NewReplacer("{key}", key, "{asker}", "@"+strings.TrimPrefix(asker, "@"),
		"{minutes}", strconv.Itoa(int(silent.Minutes()))).Replace(promptQuiet)
}
