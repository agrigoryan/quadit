// Accounts: what one program on one computer works under.

package core

// Account kinds and what an account is billed by.
const (
	AccountCLILogin = "cli_login" // the program's own sign-in on the computer
	BillingUnknown  = "unknown"
)

// Account is what one program on one runner works under: made when the
// runner registers with the program found. A hold (HeldUntil) keeps runs
// off it until then, with the reason.
type Account struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	Kind        string `json:"kind" db:"kind"` // AccountCLILogin
	Program     string `json:"program" db:"program"`
	RunnerID    string `json:"runner_id" db:"runner_id"`
	OwnerID     string `json:"owner_id" db:"owner_id"`
	Billing     string `json:"billing" db:"billing"` // BillingUnknown
	HeldUntil   int64  `json:"held_until,omitempty" db:"held_until,null"`
	HeldReason  string `json:"held_reason,omitempty" db:"held_reason"`
}
