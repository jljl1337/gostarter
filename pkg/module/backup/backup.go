package backup

import (
	"context"
	"time"
)

// Source produces the items that belong to a snapshot. Implementations are
// provided by service modules such as the database module.
type Source interface {
	// Backup returns the complete set of items this source contributes to the
	// snapshot. Items that already exist in the backend are reused by name.
	// Every new item must be written to tempDir/<item> and contain at least one
	// regular file.
	Backup(ctx context.Context, snapshotID, tempDir string, existingItems []string) (snapshotItems []string, err error)
}

// Snapshot describes one committed backup. Items is the complete list of
// immutable backend items referenced by the snapshot.
type Snapshot struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Items     []string  `json:"items"`
}

// RetentionPolicy decides which snapshots to keep. Snapshots are supplied in
// ascending creation order, oldest first. Any snapshot whose ID is not returned
// is eligible for deletion. The newest snapshot is always retained by the
// backup service regardless of the policy result.
type RetentionPolicy interface {
	Retain(ctx context.Context, snapshots []Snapshot) ([]string, error)
}

// RetentionResult reports what a retention run retained and deleted.
type RetentionResult struct {
	RetainedSnapshots []string
	DeletedSnapshots  []string
	DeletedItems      []string
}
