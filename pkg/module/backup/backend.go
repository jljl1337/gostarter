package backup

import "context"

// Backend stores immutable items and snapshot manifests. Implementations must
// not overwrite an existing item or snapshot and must make a value visible only
// after its write has completed.
type Backend interface {
	ListItems(ctx context.Context) ([]string, error)
	PutItem(ctx context.Context, name, srcDir string) error
	DeleteItem(ctx context.Context, name string) error

	ListSnapshots(ctx context.Context) ([]string, error)
	PutSnapshot(ctx context.Context, id string, manifest []byte) error
	GetSnapshot(ctx context.Context, id string) ([]byte, error)
	DeleteSnapshot(ctx context.Context, id string) error
}
