// What asks a run to work besides the inbox: Quadit itself does, for a
// review and for an improvement. The queue (a claim, the clock, Retry, a
// run's end) asks the run's asker and knows none of them; each is beside
// what it asks for.

package engine

import (
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
)

// askers are the askers there are. One of a run is the first that says so.
func askers() []asker { return []asker{reviewAsker, improveAsker} }

// asker is what holds of every run it asked.
type asker struct {
	// asked says whether it asked run.
	asked func(run core.Run) bool
	// asks says of each of runs, all of this asker's, by run, whether it
	// still asks it.
	asks func(r runReads, runs []core.Run, works map[core.ThreadID]Work) (map[string]bool, error)
	// alone says nothing else keeps such a run going: what came into the
	// agent's inbox meanwhile is for another run.
	alone bool
	// answers says whether the run's last message is an answer to somebody.
	answers func(r runReads, run core.Run) (bool, error)
}

// askerOf is what asked run; there is false when the inbox did.
func askerOf(run core.Run) (a asker, there bool) {
	all := askers()
	i := slices.IndexFunc(all, func(a asker) bool { return a.asked(run) })
	if i < 0 {
		return asker{}, false
	}
	return all[i], true
}

// askersAsk says of each of runs that an asker asked, by run, whether it
// still does.
func (r runReads) askersAsk(runs []core.Run, works map[core.ThreadID]Work) (map[string]bool, error) {
	out := map[string]bool{}
	for _, a := range askers() {
		its := slices.DeleteFunc(slices.Clone(runs), func(run core.Run) bool { return !a.asked(run) })
		if len(its) == 0 {
			continue
		}
		asks, err := a.asks(r, its, works)
		if err != nil {
			return nil, err
		}
		for _, run := range its {
			out[run.ID] = asks[run.ID]
		}
	}
	return out, nil
}
