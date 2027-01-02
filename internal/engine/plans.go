// How much of the plans behind the host's sign-ins is used, as people read
// it. Nobody is asked while nobody looks: a look at numbers no longer fresh
// has the machine that runs the agents ask the programs for new ones, which
// a next look then finds.

package engine

import (
	"context"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

const (
	// planFresh is how long a plan's numbers are taken as they are: however
	// many people look, a program is asked at most this often.
	planFresh = 5 * 60 * 1000
	// planAwaited is how long an answer is waited for before the last
	// numbers are all there is: no server may be running the agents.
	planAwaited = 60 * 1000
)

// PlanView is one program's plan as it is read.
type PlanView struct {
	Program string `json:"program"`
	// SignedIn is false for a program whose plan cannot be told because
	// nobody is signed in to it.
	SignedIn bool `json:"signed_in"`
	// Limits are its limits as they stood at ReadAt, without those that
	// started afresh since; null until they were read.
	Limits []core.PlanLimit `json:"limits"`
	ReadAt *int64           `json:"read_at"`
	// Reading says that newer numbers are on their way.
	Reading bool `json:"reading"`
}

// ReadPlans is the plan of each program the host has that works with a
// person's sign-in; one billed by an API key has none. asked says that the
// programs are to be asked anew: the runner has something to do.
func (e *Engine) ReadPlans(ctx context.Context) (plans []PlanView, asked bool, err error) {
	db, now := e.st.In(""), e.now().UnixMilli()
	var programs []core.Program
	if err := db.List(ctx, &programs, store.Q{}); err != nil {
		return nil, false, err
	}
	var logins []core.HostLogin
	if err := db.List(ctx, &logins, store.Q{Order: "program"}); err != nil {
		return nil, false, err
	}
	plans = []PlanView{}
	for _, l := range logins {
		found := slices.ContainsFunc(programs, func(p core.Program) bool { return p.Program == l.Program && p.Found })
		if !found || l.SignIn == core.SignInAPIKey {
			continue
		}
		v := PlanView{Program: l.Program, SignedIn: l.SignedIn}
		if l.SignedIn {
			if now-max(l.PlanAskedAt, l.PlanWantedAt) >= planFresh {
				if _, err := db.Update(ctx, "host_logins", map[string]any{"plan_wanted_at": now}, store.Eq("account_id", l.AccountID)); err != nil {
					return nil, false, err
				}
				l.PlanWantedAt, asked = now, true
			}
			v.Reading = l.PlanWantedAt > l.PlanAskedAt && now-l.PlanWantedAt < planAwaited
			v.ReadAt = msOrNil(l.PlanReadAt)
			if l.PlanReadAt != 0 {
				v.Limits = slices.DeleteFunc(append([]core.PlanLimit{}, l.PlanLimits...), func(p core.PlanLimit) bool {
					return p.ResetsAt != 0 && p.ResetsAt <= now
				})
			}
		}
		plans = append(plans, v)
	}
	return plans, asked, nil
}
