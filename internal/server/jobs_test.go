package server

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestALongJobKeepsItsClaim: a job that runs longer than a claim lasts has
// its claim renewed, so no other worker takes it over; one whose claim was
// taken over all the same is stopped.
func TestALongJobKeepsItsClaim(t *testing.T) {
	t.Parallel()
	const claim = 300 * time.Millisecond
	ctx := context.Background()
	s := &Server{st: testdb.SQLite(t), log: slog.New(slog.DiscardHandler)}
	claimed := func(t *testing.T) string {
		t.Helper()
		now := time.Now()
		j := core.Job{ID: id.New(), Kind: "backup", RunAt: now.UnixMilli(), Attempts: 1, ClaimedBy: "this worker",
			ClaimedUntil: now.Add(claim).UnixMilli(), CreatedAt: now.UnixMilli()}
		if err := s.st.Insert(ctx, j); err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	untilOf := func(t *testing.T, jobID string) time.Time {
		t.Helper()
		var j core.Job
		if err := s.st.Get(ctx, &j, store.Eq("id", jobID)); err != nil {
			t.Fatal(err)
		}
		return time.UnixMilli(j.ClaimedUntil)
	}

	t.Run("renewed while it runs", func(t *testing.T) {
		t.Parallel()
		job := claimed(t)
		err := s.whileClaimed(ctx, "this worker", job, claim, func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(4 * claim):
				return nil
			}
		})
		if err != nil {
			t.Fatalf("the job was stopped: %v", err)
		}
		if until := untilOf(t, job); time.Until(until) < -claim {
			t.Fatalf("the claim ran out %s ago while the job ran", -time.Until(until))
		}
	})
	t.Run("stopped when taken over", func(t *testing.T) {
		t.Parallel()
		job := claimed(t)
		err := s.whileClaimed(ctx, "this worker", job, claim, func(ctx context.Context) error {
			if _, err := s.st.Update(ctx, "jobs", map[string]any{"claimed_by": "another worker"}, store.Eq("id", job)); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * claim):
				return nil
			}
		})
		if err == nil {
			t.Fatal("the job ran on after another worker took it over")
		}
	})
}

// TestAJobRenewedMeanwhileIsNotClaimedAgain: a worker that read a job when
// its claim had run out does not claim it once the worker holding it has
// renewed the claim.
func TestAJobRenewedMeanwhileIsNotClaimedAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &Server{st: testdb.SQLite(t), log: slog.New(slog.DiscardHandler)}
	now := time.Now()
	read := core.Job{ID: id.New(), Kind: "no such kind", RunAt: now.UnixMilli(), Attempts: 1, ClaimedBy: "holder",
		ClaimedUntil: now.Add(-time.Second).UnixMilli(), CreatedAt: now.UnixMilli()}
	if err := s.st.Insert(ctx, read); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.Update(ctx, "jobs", map[string]any{"claimed_until": now.Add(time.Minute).UnixMilli()}, store.Eq("id", read.ID)); err != nil {
		t.Fatal(err)
	}
	s.runJob(ctx, "late reader", read)
	var j core.Job
	if err := s.st.Get(ctx, &j, store.Eq("id", read.ID)); err != nil {
		t.Fatal(err)
	}
	if j.ClaimedBy != "holder" || j.DoneAt != 0 {
		t.Fatalf("the job is %+v: another worker claimed it from its holder", j)
	}
}

// TestAJobReadBeforeItWasPutOffIsNotClaimed: a job read while due, and put
// off since (tried, and to be tried again later), is not claimed on that
// read before its new time.
func TestAJobReadBeforeItWasPutOffIsNotClaimed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &Server{st: testdb.SQLite(t), log: slog.New(slog.DiscardHandler)}
	now := time.Now()
	read := core.Job{ID: id.New(), Kind: "no such kind", RunAt: now.UnixMilli(), Attempts: 1, CreatedAt: now.UnixMilli()}
	if err := s.st.Insert(ctx, read); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.Update(ctx, "jobs", map[string]any{"run_at": now.Add(time.Hour).UnixMilli()}, store.Eq("id", read.ID)); err != nil {
		t.Fatal(err)
	}
	s.runJob(ctx, "late reader", read)
	var j core.Job
	if err := s.st.Get(ctx, &j, store.Eq("id", read.ID)); err != nil {
		t.Fatal(err)
	}
	if j.ClaimedBy != "" || j.Attempts != 1 || j.DoneAt != 0 {
		t.Fatalf("the job is %+v: it was claimed before its time", j)
	}
}
