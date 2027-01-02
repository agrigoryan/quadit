// Programs and accounts: what the host that runs the agents found of each
// program, and what each works under.

package core

// Program is what the probe last found of one program on the host that
// runs the agents (one row per Programs entry): whether it is installed,
// its version and path. ObsSeq counts the probes begun; SeenSeq is the one
// these facts are from (0: never seen), CheckedAt when.
type Program struct {
	Program string `json:"program" db:"program"`
	Found   bool   `json:"found" db:"found"`
	Version string `json:"version,omitempty" db:"version"`
	Path    string `json:"-" db:"path"`
	// SignInCommand is what a person types on that host to sign it in for
	// its runs.
	SignInCommand string `json:"-" db:"sign_in_command"`
	// Models are those it offers, as it last listed them; none before it
	// ever did. A list that could not be read leaves the last one.
	Models    []Model `json:"models,omitempty" db:"models,json"`
	ObsSeq    int64   `json:"-" db:"obs_seq"`
	SeenSeq   int64   `json:"-" db:"seen_seq"`
	CheckedAt int64   `json:"checked_at,omitempty" db:"checked_at,null"`
}

// Isolation modes for running agents (AgentSettings.Isolation, Worktree.Isolation).
const (
	IsolationHost      = "host"
	IsolationContainer = "container"
)

// IsolationModes are the supported values of AgentSettings.Isolation.
var IsolationModes = []string{IsolationHost, IsolationContainer}

// Setups: whose settings the agents' programs work with under the host's
// own sign-ins (AgentSettings.Setup). Clean: what Quadit gives them and the
// project's folder holds, nothing a person set up for themselves. Personal:
// each program as it is in the terminal of whoever uses the computer, in its
// normal folder. An api_key account works clean always.
const (
	SetupClean    = "clean"
	SetupPersonal = "personal"
	// SetupDefault is the one a new install begins with.
	SetupDefault = SetupClean
)

// Setups are the values of AgentSettings.Setup.
var Setups = []string{SetupClean, SetupPersonal}

// Account kinds: a host_login uses the host machine's own CLI sign-in; an
// api_key runs with an isolated home directory and its own API key.
const (
	AccountHostLogin = "host_login"
	AccountAPIKey    = "api_key"
)

// Account is what one program works under: either the host's sign-in
// (install-wide, WorkspaceID == "") or an API-key account (install-wide when
// WorkspaceID == "", or owned by one workspace). A hold (HeldUntil, HeldReason)
// keeps runs off it until then; LimitStreak counts usage limits met in a row
// and LimitSeq is the observation (Run.LoginSeq) the last one or the last
// success after an accept was written at.
type Account struct {
	ID             string `json:"id" db:"id"`
	Kind           string `json:"kind" db:"kind"` // AccountHostLogin, AccountAPIKey
	Program        string `json:"program" db:"program"`
	WorkspaceID    string `json:"workspace_id,omitempty" db:"workspace_id,null"`
	Name           string `json:"name,omitempty" db:"name"`
	ContainerImage string `json:"container_image,omitempty" db:"container_image"`
	HeldUntil      int64  `json:"held_until,omitempty" db:"held_until,null"`
	HeldReason     string `json:"held_reason,omitempty" db:"held_reason,null"` // RunUsageLimit
	LimitStreak    int    `json:"limit_streak,omitempty" db:"limit_streak"`
	LimitSeq       int64  `json:"-" db:"limit_seq"`
	CreatedAt      int64  `json:"created_at" db:"created_at"`
	RemovedAt      int64  `json:"removed_at,omitempty" db:"removed_at,null"`
}

// AccountKey holds the credential link for an AccountAPIKey account: for a
// workspace-owned account it points to a row in secrets (SecretID); for an
// install-level account it holds the sealed value directly (Value). ObsSeq
// increments on each grant so Run.LoginSeq is monotonic for usage-limit holds.
type AccountKey struct {
	AccountID   string `json:"account_id" db:"account_id"`
	Program     string `json:"program" db:"program"`
	WorkspaceID string `json:"workspace_id,omitempty" db:"workspace_id,null"`
	SecretID    string `json:"secret_id,omitempty" db:"secret_id,null"`
	Value       string `json:"-" db:"value"`
	ObsSeq      int64  `json:"-" db:"obs_seq"`
	CreatedBy   string `json:"created_by,omitempty" db:"created_by,null"`
	UpdatedAt   int64  `json:"updated_at" db:"updated_at"`
	// RefusedAt is when the last run whose program refused the key was
	// given it: no run is given a key refused since it last changed.
	RefusedAt int64 `json:"-" db:"refused_at,null"`
}

// HostLogin is a program's sign-in on the host, the account a host_login
// account is. ObsSeq counts the observations begun (a probe, a grant);
// SignedSeq and SignedPhase are the observation SignedIn is from (phase 0
// a probe, 1 a launch's accept, 2 a launch's end): a later one wins.
type HostLogin struct {
	AccountID   string `json:"account_id" db:"account_id"`
	Program     string `json:"program" db:"program"`
	SignedIn    bool   `json:"signed_in" db:"signed_in"`
	SignIn      string `json:"sign_in" db:"sign_in"` // SignIn*
	ObsSeq      int64  `json:"-" db:"obs_seq"`
	SignedSeq   int64  `json:"-" db:"signed_seq"`
	SignedPhase int    `json:"-" db:"signed_phase"`
	CheckedAt   int64  `json:"checked_at,omitempty" db:"checked_at,null"`
	// PlanLimits are how much of its plan is used, as the program told it
	// at PlanReadAt; an answer that did not come leaves the last one.
	// PlanAskedAt is when it was last asked, PlanWantedAt when somebody
	// last looked at numbers no longer fresh.
	PlanLimits   []PlanLimit `json:"-" db:"plan_limits,json"`
	PlanReadAt   int64       `json:"-" db:"plan_read_at,null"`
	PlanAskedAt  int64       `json:"-" db:"plan_asked_at,null"`
	PlanWantedAt int64       `json:"-" db:"plan_wanted_at,null"`
}

// How a program is signed in on the host (HostLogin.SignIn).
const (
	SignInSubscription = "subscription"
	SignInAPIKey       = "api_key"
	SignInUnknown      = "unknown"
)

// The phases of a sign-in observation (HostLogin.SignedPhase).
const (
	SignedByProbe  = 0
	SignedByAccept = 1
	SignedByEnd    = 2
)

// AgentSettings is the install's one row of how its agents run: whether
// at all, how many at once, and paused; whether a workspace made from
// now on may run them (WorkspaceAgents.Allowed); and whether work a stop
// of Quadit cut short goes on by itself.
type AgentSettings struct {
	ID                   int  `json:"-" db:"id"` // always 1
	Enabled              bool `json:"enabled" db:"enabled"`
	Parallel             *int `json:"parallel" db:"parallel"` // the install admin's choice, 1 to AgentsParallelMost; nil: the default (AtOnce)
	Paused               bool `json:"paused" db:"paused"`
	NewWorkspacesAllowed bool `json:"new_workspaces_allowed" db:"new_workspaces_allowed"`
	// ContinueInterrupted: work cut short as Quadit stopped under it goes
	// on by itself once Quadit runs again; off, it waits for its person.
	ContinueInterrupted bool   `json:"continue_interrupted" db:"continue_interrupted"`
	Isolation           string `json:"isolation" db:"isolation"` // IsolationHost, IsolationContainer
	ContainerImage      string `json:"container_image,omitempty" db:"container_image"`
	Setup               string `json:"setup" db:"setup"` // SetupClean, SetupPersonal
	UpdatedAt           int64  `json:"updated_at" db:"updated_at"`
	UpdatedBy           string `json:"updated_by,omitempty" db:"updated_by,null"`
}

// AtOnce is the number of runs at once in force on the install: the one its
// admin chose, else AgentsParallelDefault.
func (s AgentSettings) AtOnce() int {
	if s.Parallel == nil {
		return AgentsParallelDefault
	}
	return *s.Parallel
}

// WorkspaceAgents is a workspace's use of the install's agents: what the
// install admin grants it (Allowed, Ceiling, Roots) and how its own admins
// run them within that (Enabled, Parallel). One row per workspace, made
// with it.
type WorkspaceAgents struct {
	WorkspaceID string `json:"-" db:"workspace_id"`
	// Allowed: it may run agents on this install.
	Allowed bool `json:"allowed" db:"allowed"`
	// Ceiling is its most runs at once; nil: the install's own limit.
	Ceiling *int `json:"ceiling" db:"ceiling"`
	// Roots are the folders its admins may point a project into, absolute
	// and in the system's own form; none: only an install admin sets a
	// project's folder.
	Roots []string `json:"roots" db:"roots,json"`
	// Enabled is its admins' switch.
	Enabled bool `json:"enabled" db:"enabled"`
	// Parallel is its admins' runs at once, at most the ceiling; nil: the
	// ceiling.
	Parallel *int `json:"parallel" db:"parallel"`
	// AtLimit is, by program, the one that goes on with its work while it is
	// at its usage limit, as its admins set it; none: the work waits.
	AtLimit    map[string]string `json:"at_limit" db:"at_limit,json"`
	UpdatedSeq int64             `json:"updated_seq" db:"updated_seq"`
}

// Limit is the number of runs at once in force for the workspace, of an
// install that takes install at once: the least of its parallel, its
// ceiling and the install's.
func (w WorkspaceAgents) Limit(install int) int {
	n := install
	for _, p := range []*int{w.Parallel, w.Ceiling} {
		if p != nil {
			n = min(n, *p)
		}
	}
	return n
}

// Runs reports whether the workspace's runs may be granted, and its
// operations started: allowed by the install admin and on by its own.
func (w WorkspaceAgents) Runs() bool { return w.Allowed && w.Enabled }

// How many runs the install's agents take at once: by default, and at most.
const (
	AgentsParallelDefault = 10
	AgentsParallelMost    = 16
)
