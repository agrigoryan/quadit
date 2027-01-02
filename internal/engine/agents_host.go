// The install's agents as people read and change them (design note v3.2,
// 4.1): the admin's read, the settings, the requests to the host and
// their projection.

package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// The refusals of the agents' host (4).
const (
	CodeInUse         = "in_use"
	CodeSourceChanged = "source_changed"
	CodeWorktreesLive = "worktrees_live"
	// CodeAgentsUnbound: no server has run the agents yet (the hold has no
	// host): nothing can be asked of them until an install admin starts
	// them on a server. Not agents_elsewhere, which is another server's
	// hold.
	CodeAgentsUnbound  = "agents_unbound"
	CodeHolderAlive    = "holder_alive"
	CodeHoldChanged    = "hold_changed"
	CodeSourceChanging = "source_changing"
	// CodeAgentsElsewhere: another server runs the agents, not this one
	// (a run's call, or what this server would do as their holder).
	CodeAgentsElsewhere = "agents_elsewhere"
	// CodeOutsideRoots: a workspace admin who is not an install admin
	// tried to set, change, repin or clear a project's source outside the
	// folders the install admin gave the workspace.
	CodeOutsideRoots = "outside_roots"
	// CodeUnpushedWork: retiring a git source while its done merges still
	// have unpushed commits in the server-managed clone (E46).
	CodeUnpushedWork = "unpushed_work"
)

// agentsUnboundWords are agents_unbound's, wherever it is answered.
const agentsUnboundWords = "no server runs the agents yet: an install admin starts them on the server whose machine should run them"

// requestsShown is how many requests the admin's read lists.
const requestsShown = 20

// AgentsAdmin is GET /admin/agents (4.1).
type AgentsAdmin struct {
	Enabled              bool          `json:"enabled"`
	CanHold              bool          `json:"can_hold"`
	Parallel             int           `json:"parallel"`
	Paused               bool          `json:"paused"`
	NewWorkspacesAllowed bool          `json:"new_workspaces_allowed"`
	ContinueInterrupted  bool          `json:"continue_interrupted"`
	Setup                string        `json:"setup"` // core.Setups
	Isolation            string        `json:"isolation"`
	ContainerImage       string        `json:"container_image,omitempty"`
	Hold                 HoldView      `json:"hold"`
	Programs             []ProgramView `json:"programs"`
	Logins               []LoginView   `json:"logins"`
	// CanSignIn: the reader can start a program's sign-in, and its page
	// opens in their own browser (the server's to say).
	CanSignIn  bool              `json:"can_sign_in"`
	Accounts   []AccountView     `json:"accounts"`
	Open       OpenCounts        `json:"open"`
	Quarantine []QuarantineView  `json:"quarantine"`
	Requests   []HostRequestView `json:"requests"`
	// PassEnv are the names this server passes its agents' programs
	// (--agents-pass-env), the server's to say; never the values.
	PassEnv  []string           `json:"pass_env"`
	Settings core.AgentSettings `json:"-"`
}

// HoldView is the hold as an install admin reads it.
type HoldView struct {
	HostID     *string `json:"host_id"`
	ThisHost   string  `json:"this_host"`
	Fence      int64   `json:"fence"`
	Binding    int64   `json:"binding"`
	TakenAt    *int64  `json:"taken_at"`
	BoundAt    *int64  `json:"bound_at"`
	HolderHere bool    `json:"holder_here"`
}

// ProgramView is a program as the host's last probe found it.
type ProgramView struct {
	Program string `json:"program"`
	Found   bool   `json:"found"`
	Version string `json:"version"`
	// Models are those it offers, as it last listed them; none while no
	// list was read.
	Models []core.Model `json:"models"`
	Path   string       `json:"path"`
	// SignInCommand is what to type on that machine to sign it in.
	SignInCommand string `json:"sign_in_command"`
	CheckedAt     *int64 `json:"checked_at"`
}

// LoginView is a program's sign-in on the host, with its account's hold.
type LoginView struct {
	AccountID string `json:"account_id"`
	Program   string `json:"program"`
	SignedIn  bool   `json:"signed_in"`
	// Looking says that nobody is known to be signed in because the host
	// has yet to look, or is looking again, as after another setup.
	Looking     bool    `json:"looking"`
	CheckedAt   *int64  `json:"checked_at"`
	HeldUntil   *int64  `json:"held_until"`
	HeldReason  *string `json:"held_reason"`
	LimitStreak int     `json:"limit_streak"`
}

// OpenCounts are what is under way.
type OpenCounts struct {
	Runs       int `json:"runs"`
	Operations int `json:"operations"`
	// GoOn and Wait are how many of the runs would go on by themselves
	// once Quadit runs again if it stopped now, and how many would wait for
	// their person (OpenNow).
	GoOn int `json:"-"`
	Wait int `json:"-"`
}

// QuarantineView is an open quarantine.
type QuarantineView struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // group, everything
	Words string `json:"words"`
	Since int64  `json:"since"`
	// Foreign is one of an earlier binding of the agents: it keeps
	// nothing now, and its clear closes it at once.
	Foreign bool `json:"foreign,omitempty"`
}

// HostRequestView is a request as its readers see it: never its
// arguments.
type HostRequestView struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	State      string          `json:"state"`
	Reason     string          `json:"reason,omitempty"`
	Answer     json.RawMessage `json:"answer,omitempty"`
	AskedAt    int64           `json:"asked_at"`
	TakenAt    int64           `json:"taken_at,omitempty"`
	AnsweredAt int64           `json:"answered_at,omitempty"`
	ProjectID  string          `json:"project_id,omitempty"`
	AskedBy    string          `json:"-"`
}

// ViewRequest is q as an admin who may see paths reads it: an install
// admin, or a project's for a project's request.
func ViewRequest(q core.HostRequest) HostRequestView { return ViewRequestFor(q, true) }

// ViewRequestFor is q as its reader sees it (3.9): the answer never with
// the holder's ids of a folder or repository; with paths only when paths
// (an install admin, a project's admin).
func ViewRequestFor(q core.HostRequest, paths bool) HostRequestView {
	return HostRequestView{ID: q.ID, Kind: q.Kind, State: q.State, Reason: q.Reason, Answer: answerFor(q.Answer, paths), AskedAt: q.AskedAt,
		TakenAt: q.TakenAt, AnsweredAt: q.AnsweredAt, ProjectID: q.ProjectID, AskedBy: q.AskedBy}
}

// answerHides are the answer fields no reader sees: the holder's ids of
// a folder and a repository. answerPaths are those only an admin sees:
// paths on the holder's machine, a tree's facts, which list the paths
// inside it, and the group records a clear could not read (file names in
// the agents' folder).
var answerHides, answerPaths = []string{"folder_id", "common_id"}, []string{"path", "toplevel", "common", "facts", "folders", "unreadable"}

// answerFor is a request's answer as a reader sees it; one that is no
// object is shown as it is.
func answerFor(answer json.RawMessage, paths bool) json.RawMessage {
	var fields map[string]json.RawMessage
	if len(answer) == 0 || json.Unmarshal(answer, &fields) != nil {
		return answer
	}
	hide := answerHides
	if !paths {
		hide = append(slices.Clip(hide), answerPaths...)
	}
	for _, f := range hide {
		delete(fields, f)
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return nil
	}
	return out
}

func msOrNil(ms int64) *int64 {
	if ms == 0 {
		return nil
	}
	return &ms
}

// ReadAgents is the admin's read of the install's agents. thisHost is
// this machine's host id; here says this process holds the agents;
// canHold, that it was started to.
func (e *Engine) ReadAgents(ctx context.Context, thisHost string, here, canHold bool) (AgentsAdmin, error) {
	var out AgentsAdmin
	db, in := e.st.In(""), e.st.Install()
	err := func() error {
		hold, err := heldBy(ctx, in)
		if err != nil {
			return err
		}
		var settings core.AgentSettings
		if _, err := store.Find(ctx, db, &settings, store.Eq("id", 1)); err != nil {
			return err
		}
		out = AgentsAdmin{Enabled: settings.Enabled, CanHold: canHold, Parallel: settings.AtOnce(), Paused: settings.Paused,
			NewWorkspacesAllowed: settings.NewWorkspacesAllowed, ContinueInterrupted: settings.ContinueInterrupted, Setup: cmp.Or(settings.Setup, core.SetupDefault), Isolation: cmp.Or(settings.Isolation, core.IsolationHost),
			ContainerImage: settings.ContainerImage, Settings: settings,
			Programs: []ProgramView{}, Logins: []LoginView{}, Accounts: []AccountView{}, Quarantine: []QuarantineView{}, Requests: []HostRequestView{},
			Hold: HoldView{ThisHost: thisHost, Fence: hold.Fence, Binding: hold.Binding, TakenAt: msOrNil(hold.TakenAt), BoundAt: msOrNil(hold.BoundAt),
				HolderHere: here}}
		if hold.HostID != "" {
			out.Hold.HostID = &hold.HostID
		}
		var programs []core.Program
		if err := db.List(ctx, &programs, store.Q{Order: "program"}); err != nil {
			return err
		}
		for _, p := range programs {
			out.Programs = append(out.Programs, ProgramView{Program: p.Program, Found: p.Found, Version: p.Version, Models: append([]core.Model{}, p.Models...), Path: p.Path, SignInCommand: p.SignInCommand, CheckedAt: msOrNil(p.CheckedAt)})
		}
		var logins []core.HostLogin
		if err := db.List(ctx, &logins, store.Q{Order: "program"}); err != nil {
			return err
		}
		var accounts []core.Account
		if err := db.List(ctx, &accounts, store.Q{}); err != nil {
			return err
		}
		held := map[string]core.Account{}
		for _, a := range accounts {
			held[a.ID] = a
		}
		for _, l := range logins {
			a := held[l.AccountID]
			v := LoginView{AccountID: l.AccountID, Program: l.Program, SignedIn: l.SignedIn, CheckedAt: msOrNil(l.CheckedAt), HeldUntil: msOrNil(a.HeldUntil),
				LimitStreak: a.LimitStreak}
			if a.HeldReason != "" {
				v.HeldReason = &a.HeldReason
			}
			out.Logins = append(out.Logins, v)
		}
		if out.Accounts, err = e.ReadInstallAccounts(ctx); err != nil {
			return err
		}
		if out.Open.Runs, err = in.Occupancy(ctx, hold.Binding); err != nil {
			return err
		}
		if out.Open.Operations, err = in.OpenOperations(ctx, hold.Binding); err != nil {
			return err
		}
		qs, err := in.Quarantines(ctx)
		if err != nil {
			return err
		}
		for _, q := range qs {
			kind := "group"
			if q.Everything {
				kind = "everything"
			}
			out.Quarantine = append(out.Quarantine, QuarantineView{ID: q.ID, Kind: kind, Words: q.Words, Since: q.Since,
				Foreign: q.Binding != hold.Binding})
		}
		reqs, err := in.Requests(ctx, requestsShown)
		for _, q := range reqs {
			out.Requests = append(out.Requests, ViewRequest(asOf(q, hold.Binding)))
		}
		looking := slices.ContainsFunc(out.Requests, func(q HostRequestView) bool { return q.Kind == core.RequestProbe && q.State == core.RequestOpen })
		for i, l := range out.Logins {
			out.Logins[i].Looking = !l.SignedIn && (looking || l.CheckedAt == nil)
		}
		return err
	}()
	return out, err
}

// AgentsChange is a change of the install's agent settings: only what is
// sent changes.
type AgentsChange struct {
	Enabled              *bool   `json:"enabled"`
	Parallel             *int    `json:"parallel"`
	Paused               *bool   `json:"paused"`
	NewWorkspacesAllowed *bool   `json:"new_workspaces_allowed"`
	ContinueInterrupted  *bool   `json:"continue_interrupted"`
	Setup                *string `json:"setup"`
	Isolation            *string `json:"isolation"`
	ContainerImage       *string `json:"container_image"`
}

const containerImageMost = 256

// cleanContainerImage validates an OCI image reference (empty clears it).
func cleanContainerImage(raw string) (string, error) {
	img := strings.TrimSpace(raw)
	if img == "" {
		return "", nil
	}
	if len(img) > containerImageMost || strings.HasPrefix(img, "-") ||
		strings.ContainsFunc(img, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", invalid("container_image", "give a valid container image reference without whitespace or leading -")
	}
	return img, nil
}

// SetAgents changes the install's agent settings, as by.
func (e *Engine) SetAgents(ctx context.Context, by string, ch AgentsChange) error {
	set := map[string]any{"updated_at": e.now().UnixMilli(), "updated_by": by}
	if ch.Enabled != nil {
		set["enabled"] = *ch.Enabled
	}
	if ch.Paused != nil {
		set["paused"] = *ch.Paused
	}
	if ch.NewWorkspacesAllowed != nil {
		set["new_workspaces_allowed"] = *ch.NewWorkspacesAllowed
	}
	if ch.ContinueInterrupted != nil {
		set["continue_interrupted"] = *ch.ContinueInterrupted
	}
	if ch.Parallel != nil {
		if *ch.Parallel < 1 || *ch.Parallel > core.AgentsParallelMost {
			return invalid("parallel", "parallel is how many runs at once: 1 to %d", core.AgentsParallelMost)
		}
		set["parallel"] = *ch.Parallel
	}
	if ch.Setup != nil {
		if !slices.Contains(core.Setups, *ch.Setup) {
			return oneOf("setup", "setup", *ch.Setup, core.Setups)
		}
		set["setup"] = *ch.Setup
	}
	if ch.Isolation != nil {
		iso := strings.TrimSpace(*ch.Isolation)
		if !slices.Contains(core.IsolationModes, iso) {
			return oneOf("isolation", "isolation", iso, core.IsolationModes)
		}
		set["isolation"] = iso
	}
	if ch.ContainerImage != nil {
		img, err := cleanContainerImage(*ch.ContainerImage)
		if err != nil {
			return err
		}
		set["container_image"] = img
	}
	if len(set) == 2 {
		return invalid("", "send enabled, parallel, paused, new_workspaces_allowed, continue_interrupted, setup, isolation or container_image")
	}
	return e.st.Atomic(ctx, func(db store.DB) error {
		// Told by the write itself whether the setup is another: of two
		// changes at once, on two servers, each sees what the other left.
		another := int64(0)
		if ch.Setup != nil {
			var err error
			if another, err = db.Update(ctx, "agent_settings", map[string]any{"setup": *ch.Setup}, store.Eq("id", 1), store.Ne("setup", *ch.Setup)); err != nil {
				return err
			}
		}
		if n, err := db.Update(ctx, "agent_settings", set, store.Eq("id", 1)); err != nil || n == 0 {
			return cmp.Or(err, errors.New("the agents' settings are not there: the server makes them at its start"))
		}
		if another == 0 {
			return nil
		}
		return e.forgetSignIns(ctx, db, by)
	})
}

// forgetSignIns is for another setup in force: what was seen of the
// programs' sign-ins was of the one before, so none counts until the host
// looked again, which it is asked to, as by. What a probe or a run begun
// before still has to say is of an earlier observation, and passed over.
func (e *Engine) forgetSignIns(ctx context.Context, db store.DB, by string) error {
	now := e.now().UnixMilli()
	var logins []core.HostLogin
	if err := db.List(ctx, &logins, store.Q{}); err != nil {
		return err
	}
	for _, l := range logins {
		if _, err := db.Update(ctx, "host_logins", map[string]any{"signed_in": false, "sign_in": core.SignInUnknown, "obs_seq": l.ObsSeq + 1,
			"plan_limits": nil, "plan_read_at": nil, "plan_asked_at": nil, "plan_wanted_at": nil,
			"signed_seq": l.ObsSeq + 1, "signed_phase": core.SignedByProbe, "checked_at": now}, store.Eq("account_id", l.AccountID)); err != nil {
			return err
		}
	}
	_, err := askHost(ctx, db, now, by, "", "", core.RequestProbe, struct{}{})
	if refusal := new(Error); errors.As(err, &refusal) && refusal.Code == CodeAgentsUnbound {
		return nil // no host yet: the first looks as it starts
	}
	return err
}

// HostRequest reads one request to the host, as it stands (asOf).
func (e *Engine) HostRequest(ctx context.Context, requestID string) (core.HostRequest, bool, error) {
	return e.requestAsOf(ctx, func(in store.Install) (core.HostRequest, bool, error) { return in.Request(ctx, requestID) })
}

// ProjectRequest is a project's newest source_* request, as it stands
// (asOf).
func (e *Engine) ProjectRequest(ctx context.Context, projectID string) (core.HostRequest, bool, error) {
	return e.requestAsOf(ctx, func(in store.Install) (core.HostRequest, bool, error) { return in.ProjectRequest(ctx, projectID) })
}

func (e *Engine) requestAsOf(ctx context.Context, read func(store.Install) (core.HostRequest, bool, error)) (core.HostRequest, bool, error) {
	in := e.st.Install()
	q, there, err := read(in)
	if err != nil || !there {
		return q, there, err
	}
	hold, err := heldBy(ctx, in)
	return asOf(q, hold.Binding), true, err
}

// ReasonAgentsMoved is the reason of a request left open by an earlier
// binding of the agents (a rebind, a restore): no holder answers it now.
const ReasonAgentsMoved = "agents_moved"

// asOf is q as it stands under binding: one still open of another binding
// is refused, agents_moved, which no wait outlasts (S21).
func asOf(q core.HostRequest, binding int64) core.HostRequest {
	if q.State == core.RequestOpen && q.Binding != binding {
		q.State, q.Reason = core.RequestRefused, ReasonAgentsMoved
	}
	return q
}

// AskHost writes a request of the install (no workspace) to the host,
// as by: refused agents_unbound while no host holds the agents.
func (e *Engine) AskHost(ctx context.Context, by, kind string, args any) (core.HostRequest, error) {
	var q core.HostRequest
	err := e.st.Atomic(ctx, func(db store.DB) (err error) {
		q, err = askHost(ctx, db, e.now().UnixMilli(), by, "", "", kind, args)
		return err
	})
	return q, err
}

// askHost inserts a request under the hold's binding, in db's write.
func askHost(ctx context.Context, db store.DB, now int64, by, workspaceID, projectID, kind string, args any) (core.HostRequest, error) {
	hold, err := heldBy(ctx, db.Install())
	if err != nil {
		return core.HostRequest{}, err
	}
	if hold.HostID == "" {
		return core.HostRequest{}, &Error{Code: CodeAgentsUnbound, Message: agentsUnboundWords}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return core.HostRequest{}, err
	}
	q := core.HostRequest{ID: id.New(), Kind: kind, Args: raw, AskedBy: by, WorkspaceID: workspaceID, ProjectID: projectID, Binding: hold.Binding,
		State: core.RequestOpen, AskedAt: now}
	return q, db.Install().AskRequest(ctx, q)
}

// heldBy reads the hold as people's reads and writes see it: none taken
// yet (no row before the first start that may hold) is a hold never
// taken.
func heldBy(ctx context.Context, in store.Install) (core.AgentHold, error) {
	hold, err := in.HoldRead(ctx, false)
	if errors.As(err, new(*store.NotFoundError)) {
		return core.AgentHold{}, nil
	}
	return hold, err
}

// AskClearQuarantine asks the host to clear an open quarantine, as by
// (an install admin): with stop, its group's members signaled first. One
// of an earlier binding, which no holder reads now, is closed at once,
// cleared by by, with no request: cleared true.
func (e *Engine) AskClearQuarantine(ctx context.Context, by, quarantineID string, stop bool) (q core.HostRequest, cleared bool, err error) {
	err = e.st.Atomic(ctx, func(db store.DB) error {
		open, err := db.Install().Quarantines(ctx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(open, func(o core.Quarantine) bool { return o.ID == quarantineID })
		if i < 0 {
			return notFound("quarantine", quarantineID)
		}
		now := e.now().UnixMilli()
		hold, err := heldBy(ctx, db.Install())
		if err != nil {
			return err
		}
		if open[i].Binding != hold.Binding {
			cleared = true
			return db.Install().Unquarantine(ctx, open[i].Binding, open[i].Record, core.QuarantineCleared, by, now)
		}
		q, err = askHost(ctx, db, now, by, "", "", core.RequestQuarantineClear, seam.QuarantineArgs{Record: open[i].Record, Stop: stop})
		return err
	})
	return q, cleared, err
}

// OpenNow counts the runs and operations under way under the hold's
// binding: what the desktop asks about before it quits.
func (e *Engine) OpenNow(ctx context.Context) (OpenCounts, error) {
	var out OpenCounts
	in := e.st.Install()
	hold, err := heldBy(ctx, in)
	if err != nil {
		return out, err
	}
	if out.Runs, err = in.Occupancy(ctx, hold.Binding); err != nil {
		return out, err
	}
	if out.Operations, err = in.OpenOperations(ctx, hold.Binding); err != nil {
		return out, err
	}
	out.GoOn, out.Wait, err = ifCut(ctx, e.st.In(""), hold.Binding, e.now().UnixMilli())
	return out, err
}
