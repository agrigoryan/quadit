package hub

import "sync"

// Transcripts wakes whoever follows a run's transcript (a live stream of
// it) when the run's transcript moves. Like the Hub it carries no data,
// only "run R moved": a follower reads the transcript from the database.
// It keeps a run only while someone follows it, and a writer never waits
// for a follower: a follower busy elsewhere finds one wake-up waiting for
// however many moves came meanwhile.
type Transcripts struct {
	mu        sync.Mutex
	followers map[string]map[chan struct{}]bool // by run id
}

// NewTranscripts makes a Transcripts no one follows yet.
func NewTranscripts() *Transcripts {
	return &Transcripts{followers: map[string]map[chan struct{}]bool{}}
}

// Follow starts following run runID: the channel receives a wake-up after
// each move of the run from now on, at most one waiting at a time. A
// follower calls Follow before it first reads the transcript, so that no
// move between the read and the wait is lost, and stop when it is done.
func (tr *Transcripts) Follow(runID string) (moved <-chan struct{}, stop func()) {
	ch := make(chan struct{}, 1)
	tr.mu.Lock()
	if tr.followers[runID] == nil {
		tr.followers[runID] = map[chan struct{}]bool{}
	}
	tr.followers[runID][ch] = true
	tr.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			tr.mu.Lock()
			defer tr.mu.Unlock()
			delete(tr.followers[runID], ch)
			if len(tr.followers[runID]) == 0 {
				delete(tr.followers, runID)
			}
		})
	}
}

// Moved wakes every follower of run runID, without waiting for any.
func (tr *Transcripts) Moved(runID string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for ch := range tr.followers[runID] {
		select {
		case ch <- struct{}{}:
		default: // one wake-up waits already
		}
	}
}
