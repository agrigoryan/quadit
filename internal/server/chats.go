// Chats: an agent's conversation with its person about a project, which
// the store keeps as a task of kind chat (core.TaskChat). A chat is never
// shown as a task: the task lists leave it out (store.TaskFilter), and
// what else names tasks leaves out what is said in one.

package server

import (
	"context"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// chatsAmong says which of the task ids are chats'.
func (who *viewer) chatsAmong(ctx context.Context, taskIDs []string) (map[string]bool, error) {
	ids := slices.Compact(slices.Sorted(slices.Values(keep(taskIDs, func(id string) bool { return id != "" }))))
	chats, err := store.ListIn[core.Task](ctx, who.db, "id", ids, store.Eq("kind", string(core.TaskChat)))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, t := range chats {
		out[t.ID] = true
	}
	return out, nil
}
