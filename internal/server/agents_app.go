package server

// The install's agents as the desktop app that runs this server asks
// about them before it quits (design note v3.2, 3.1, 4.1): what is under
// way, and a quit pause, in memory, that admits no new run or operation
// while the app asks its person. Only the app, from this machine: the
// loopback address and its key, both checked in the route.

import (
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
)

// quitPauseFor is how long a quit pause lasts unless the app's read
// renews it (every 10 s).
const quitPauseFor = 60 * time.Second

// quitPause is the desktop's quit pause: until when, Unix ms; 0 none.
type quitPause struct{ until atomic.Int64 }

// holds says the pause holds at now.
func (q *quitPause) holds(now time.Time) bool { return q.until.Load() > now.UnixMilli() }

func (s *Server) appAgentsRoutes() []route {
	return []route{
		{"GET /api/v1/app/agents", s.public(s.handleAppAgents), "The desktop app that runs this server, from this machine with its key: the runs and operations under way, how many of the runs would go on by themselves after a quit and how many would wait for their person, the quit pause, and whether this server holds the agents. A read renews a quit pause.", "", "install"},
		{"POST /api/v1/app/agents/pause", s.public(s.handlePauseForQuit), "The desktop app pauses the agents while it asks about quitting: no new run or operation starts for 60 s, renewed by its read. Answers as the read.", "", "install"},
		{"POST /api/v1/app/agents/resume", s.public(s.handleResumeAfterQuit), "The desktop app ends its quit pause. Answers as the read.", "", "install"},
		{"POST /api/v1/admin/agents/quarantine/{id}/clear", s.signedIn(s.installAdmin(s.handleClearQuarantine)), "Ask the machine that runs the agents to clear a quarantine: its group's processes signaled first (?stop=false: only looked at), then cleared once proven gone. 202 {request}; refused still_held with the processes left.", "stop: false to look without signaling", "install"},
		{"POST /api/v1/admin/agents/leftovers", s.signedIn(s.installAdmin(s.handleLeftovers)), "Ask the machine that runs the agents for the folders under its data that no row names. 202 {request}; its answer lists them: {folders: [{path, size, modified}]}.", "", "install"},
	}
}

// fromTheApp refuses a request that is not the app's from this machine, not
// through a proxy (A10): a loopback peer that is a trusted proxy may speak
// for someone else.
func (s *Server) fromTheApp(x *c) error {
	if !fromThisComputer(x.r) || s.isTrustedProxy(peer(x.r)) || !s.isTheApp(x.r) {
		return errNotFound("an app that runs this server")
	}
	return nil
}

// fromThisComputer says that who asks seems to be at the computer this
// server runs on: a loopback peer whose request no proxy says it forwards.
// A proxy on this computer that says nothing is taken for its person, so
// it guards nothing that must not be theirs.
func fromThisComputer(r *http.Request) bool {
	ip := net.ParseIP(peer(r))
	return ip != nil && ip.IsLoopback() && r.Header.Get("Forwarded") == "" && r.Header.Get("X-Forwarded-For") == ""
}

// peer is the address that connected.
func peer(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// appAgents is the desktop's read.
func (s *Server) appAgents(x *c) error {
	open, err := s.eng.OpenNow(x.ctx())
	if err != nil {
		return err
	}
	var until *int64
	if u := s.paused.until.Load(); u > time.Now().UnixMilli() {
		until = &u
	}
	return x.ok(map[string]any{"runs_open": open.Runs, "runs_go_on": open.GoOn, "runs_wait": open.Wait, "operations_open": open.Operations, "quit_paused_until": until, "holds": s.agentsHost().Holding()})
}

func (s *Server) handleAppAgents(x *c) error {
	if err := s.fromTheApp(x); err != nil {
		return err
	}
	if s.paused.holds(time.Now()) {
		s.paused.until.Store(time.Now().Add(quitPauseFor).UnixMilli())
	}
	return s.appAgents(x)
}

func (s *Server) handlePauseForQuit(x *c) error {
	if err := s.fromTheApp(x); err != nil {
		return err
	}
	s.paused.until.Store(time.Now().Add(quitPauseFor).UnixMilli())
	return s.appAgents(x)
}

func (s *Server) handleResumeAfterQuit(x *c) error {
	if err := s.fromTheApp(x); err != nil {
		return err
	}
	s.paused.until.Store(0)
	s.agentsHost().Wake()
	return s.appAgents(x)
}

func (s *Server) handleClearQuarantine(x *c) error {
	stop := true
	if v := x.r.URL.Query().Get("stop"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return errBad("stop is true or false")
		}
		stop = b
	}
	q, cleared, err := s.eng.AskClearQuarantine(x.ctx(), x.user.ID, x.r.PathValue("id"), stop)
	if err != nil {
		return err
	}
	if cleared {
		// An earlier binding's: closed at once, no holder asked.
		return x.ok(map[string]any{"request": nil, "cleared": true})
	}
	s.agentsHost().Wake()
	return x.json(http.StatusAccepted, map[string]any{"request": engine.ViewRequest(q)})
}

func (s *Server) handleLeftovers(x *c) error {
	q, err := s.eng.AskHost(x.ctx(), x.user.ID, core.RequestLeftovers, struct{}{})
	if err != nil {
		return err
	}
	s.agentsHost().Wake()
	return x.json(http.StatusAccepted, map[string]any{"request": engine.ViewRequest(q)})
}
