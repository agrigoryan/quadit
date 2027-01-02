// A person's request to sign a program in (sign_in): its own sign-in,
// started on this computer for them to finish in their browser, and then
// the programs probed, so that what waited for it starts.

package runner

import (
	"context"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// signIn is a program's sign-in under way.
type signIn struct {
	stop  context.CancelFunc
	ended chan struct{}
}

// signIn signs program in where the setup in force has it signed in. One
// under way already gives way: its person closed that page, or asks again,
// and some programs wait for their browser on a port that only one can have.
func (r *Runner) signIn(ctx context.Context, program string) reply {
	prog, known := agent.Known(program)
	found, there := r.program(program)
	if !known || !there {
		return refused(seam.AnswerBadArgs, nil)
	}
	ref, err := r.eng.ProbeBegin(r.d.Fence) // for the setup in force now
	if r.fenced(err) || err != nil {
		return refused(seam.AnswerInterrupted, nil)
	}
	waiting, stop := context.WithTimeout(ctx, r.t.signInWithin)
	defer stop()
	mine := &signIn{stop: stop, ended: make(chan struct{})}
	defer close(mine.ended)
	r.mu.Lock()
	before := r.signIns[program]
	r.signIns[program] = mine
	r.mu.Unlock()
	if before != nil {
		before.stop()
		<-before.ended
	}
	env := append(r.probeEnv(ref.Setup)(prog), agent.ScreenVars(r.env)...)
	err = agent.SignIn(waiting, prog, found.Path, agent.SignInIn{Env: env, Dir: r.path(dirProbe)})
	r.mu.Lock()
	last := r.signIns[program] == mine
	if last {
		delete(r.signIns, program)
	}
	r.mu.Unlock()
	if !last || ctx.Err() != nil {
		return refused(seam.AnswerInterrupted, nil) // the later one tells how it went
	}
	if err != nil {
		r.log.Info("a sign-in did not finish", "program", program, "err", err)
	}
	if r.probe(ctx) != nil { // whatever its end said: the program itself knows
		return refused(seam.AnswerInterrupted, nil)
	}
	found, _ = r.program(program)
	if found.SignedIn {
		r.readModels(ctx)        // it offers more now, and who signed it in chooses from that next
		r.readPlan(ctx, program) // it may be another person's plan now
	}
	return done(seam.SignInDone{SignedIn: found.SignedIn})
}
