// Package notify shows a desktop notification and reports honestly what happened.
package notify

// Status is the outcome class of a notification attempt.
type Status string

const (
	// StatusShown means the OS accepted the notification. It does not mean a person saw it.
	StatusShown Status = "shown"
	// StatusUnsupported means this environment cannot show notifications.
	StatusUnsupported Status = "unsupported"
	// StatusFailed means a notification was attempted and did not succeed.
	StatusFailed Status = "failed"
)

// Result is the outcome of a notification attempt. Reason is short and set
// whenever Status is not StatusShown.
type Result struct {
	Status Status `json:"status"`
	Reason string `json:"reason,omitempty"`
}
