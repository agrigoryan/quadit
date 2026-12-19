package core

// EntityID records every entity id ever used in a workspace so no two
// entities — across kinds or after a purge — ever share an id (R2).
type EntityID struct {
	WorkspaceID string `json:"workspace_id" db:"workspace_id"`
	ID          string `json:"id" db:"id"`
	Kind        string `json:"kind" db:"kind"`
}
