// Package agent models access to one existing conversation. There is deliberately
// no operation for starting, resuming or choosing a different conversation.
package agent

import "context"

type Adapter interface {
	Open(context.Context, string) (Session, error)
}

// Session is owned by a single worker. Read returns the last turn and enough
// identity to reject local input or skipped turns, never an entire transcript.
type Session interface {
	Read(context.Context) (Snapshot, error)
	Submit(ctx context.Context, input Input) (queueID string, err error)
	Withdraw(ctx context.Context, submission Submission) error
	Close()
}

// Hosts may preserve both IDs when the user edits a queued message.
type Input struct{ ClientID, Text string }

type Submission struct {
	QueueID string
	Input   Input
}

type Snapshot struct {
	// Instance identifies a live host object when the host can replace it under the same ID.
	Instance                               string
	Project, Turn, Previous, Status, Final string
	Inputs                                 []Input
	Queue                                  []Submission
}
