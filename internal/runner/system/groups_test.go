package system

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A record removed while the folder is listed (proven gone, settled by
// another act) is no record that cannot be read: a round that took it so
// would admit and reap nothing.
func TestARecordRemovedWhileListedIsNoUnreadableOne(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			id := newGroupID()
			if err := gs.writeRecord(id, GroupRecord{ID: id, Kind: GroupGit, Owner: "op/o", Pgid: 2, LeaderStart: "s"}); err != nil {
				t.Error(err)
				return
			}
			if err := gs.Remove(id); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		entries, _, err := gs.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Err != nil {
				close(done)
				wg.Wait()
				t.Fatalf("a record removed as it was listed read as unreadable: %v", e.Err)
			}
		}
	}
	close(done)
	wg.Wait()
}
