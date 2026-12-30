package backup

import "context"

// Backend stores immutable items and snapshot manifests grouped by source.
// Implementations must not overwrite an existing item or snapshot and must make
// a value visible only after its write has completed.
type Backend interface {
	ListItems(ctx context.Context, source string) ([]string, error)
	PutItem(ctx context.Context, source, name, srcDir string) error
	DeleteItem(ctx context.Context, source, name string) error

	ListSnapshots(ctx context.Context, source string) ([]string, error)
	PutSnapshot(ctx context.Context, source, id string, manifest []byte) error
	GetSnapshot(ctx context.Context, source, id string) ([]byte, error)
	DeleteSnapshot(ctx context.Context, source, id string) error
}
