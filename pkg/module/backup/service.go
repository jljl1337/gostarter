package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jljl1337/gostarter/pkg/format"
	"github.com/jljl1337/gostarter/pkg/generator"
	"github.com/jljl1337/gostarter/pkg/log"
)

const manifestVersion = 1

type namedSource struct {
	name   string
	source Source
}

type snapshotManifest struct {
	Version int `json:"version"`
	Snapshot
}

// Service creates snapshots from registered sources and applies retention to
// snapshots stored in a backend. A backend must be dedicated to one service
// instance because item garbage collection assumes no other writer is active.
type Service struct {
	backend  Backend
	tempRoot string
	policy   RetentionPolicy

	sourcesMu sync.RWMutex
	sources   []namedSource

	// gate serializes snapshot creation and retention so item collection can
	// never race with a snapshot that is being created.
	gate chan struct{}

	newSnapshotID func() string
}

// ServiceOption configures a Service.
type ServiceOption func(*Service) error

// WithLocalBackend configures a local backend rooted at dir.
func WithLocalBackend(dir string) ServiceOption {
	return func(s *Service) error {
		backend, err := NewLocalBackend(dir)
		if err != nil {
			return fmt.Errorf("failed to create local backup backend: %w", err)
		}
		return WithBackend(backend)(s)
	}
}

// WithBackend configures the backend used to store items and snapshots.
func WithBackend(backend Backend) ServiceOption {
	return func(s *Service) error {
		if backend == nil {
			return fmt.Errorf("backup backend cannot be nil")
		}
		s.backend = backend
		return nil
	}
}

// WithTempDir configures the parent directory for per-snapshot staging.
func WithTempDir(dir string) ServiceOption {
	return func(s *Service) error {
		if dir == "" {
			return fmt.Errorf("backup temporary directory cannot be empty")
		}
		s.tempRoot = dir
		return nil
	}
}

// WithKeepLastPolicy configures a keep-last retention policy that retains the
// count newest snapshots.
func WithKeepLastPolicy(count int) ServiceOption {
	return func(s *Service) error {
		policy, err := NewKeepLastPolicy(count)
		if err != nil {
			return fmt.Errorf("failed to create keep-last backup retention policy: %w", err)
		}
		return WithRetentionPolicy(policy)(s)
	}
}

// WithGFSPolicy configures a grandfather-father-son retention policy with the
// given daily, weekly, and monthly snapshot counts.
func WithGFSPolicy(daily, weekly, monthly int) ServiceOption {
	return func(s *Service) error {
		policy, err := NewGFSPolicy(daily, weekly, monthly)
		if err != nil {
			return fmt.Errorf("failed to create GFS backup retention policy: %w", err)
		}
		return WithRetentionPolicy(policy)(s)
	}
}

// WithRetentionPolicy configures the policy used by ApplyRetention.
func WithRetentionPolicy(policy RetentionPolicy) ServiceOption {
	return func(s *Service) error {
		if policy == nil {
			return fmt.Errorf("backup retention policy cannot be nil")
		}
		s.policy = policy
		return nil
	}
}

// NewService creates a backup service.
func NewService(options ...ServiceOption) (*Service, error) {
	s := &Service{
		tempRoot:      os.TempDir(),
		gate:          make(chan struct{}, 1),
		newSnapshotID: generator.NowISO8601Number,
	}

	for _, option := range options {
		if err := option(s); err != nil {
			return nil, fmt.Errorf("failed to apply backup service option: %w", err)
		}
	}

	if s.backend == nil {
		return nil, fmt.Errorf("backup backend is not configured")
	}

	return s, nil
}

// AddSource registers a source under a unique name. Source names are used for
// diagnostics and must not be changed after snapshots have been created with
// them.
func (s *Service) AddSource(name string, source Source) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("backup source name cannot be empty")
	}
	if source == nil {
		return fmt.Errorf("backup source cannot be nil")
	}

	s.sourcesMu.Lock()
	defer s.sourcesMu.Unlock()

	for _, existing := range s.sources {
		if existing.name == name {
			return fmt.Errorf("backup source %q is already registered", name)
		}
	}

	s.sources = append(s.sources, namedSource{name: name, source: source})
	return nil
}

func (s *Service) CreateSnapshotCron(ctx context.Context) error {
	snapshot, err := s.CreateSnapshot(ctx)
	if err != nil {
		log.Errorf("Backup snapshot cron failed: %v", err)
		return err
	}

	log.Infof("Created backup snapshot %s with %d item(s)", snapshot.ID, len(snapshot.Items))
	return nil
}

// CreateSnapshot collects items from every registered source, stores new items
// and then commits the snapshot manifest. A failure before the manifest is
// written never exposes a partial snapshot.
func (s *Service) CreateSnapshot(ctx context.Context) (Snapshot, error) {
	if err := s.acquire(ctx); err != nil {
		return Snapshot{}, err
	}
	defer s.release()

	sources := s.copySources()
	if len(sources) == 0 {
		return Snapshot{}, fmt.Errorf("no backup sources are registered")
	}

	existingItems, err := s.backend.ListItems(ctx)
	if err != nil {
		return Snapshot{}, fmt.Errorf("failed to list existing backup items: %w", err)
	}
	existingItems = sortedUnique(existingItems)
	existingSet := make(map[string]struct{}, len(existingItems))

	for _, item := range existingItems {
		if err := validatePathComponent(item); err != nil {
			return Snapshot{}, fmt.Errorf("backend contains invalid item name %q: %w", item, err)
		}
		existingSet[item] = struct{}{}
	}

	snapshotID := s.newSnapshotID()
	if err := validatePathComponent(snapshotID); err != nil {
		return Snapshot{}, fmt.Errorf("invalid generated snapshot ID: %w", err)
	}

	if err := os.MkdirAll(s.tempRoot, 0o700); err != nil {
		return Snapshot{}, fmt.Errorf("failed to create backup temporary root: %w", err)
	}
	workspace, err := os.MkdirTemp(s.tempRoot, "gostarter-backup-*")
	if err != nil {
		return Snapshot{}, fmt.Errorf("failed to create snapshot workspace: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(workspace); err != nil {
			log.Warnf("Failed to remove backup workspace %s: %v", workspace, err)
		}
	}()

	type pendingItem struct {
		name   string
		path   string
		source string
	}

	var (
		pending       []pendingItem
		snapshotItems []string
		claimed       = make(map[string]string)
	)

	for i, named := range sources {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}

		sourceTempDir := filepath.Join(workspace, fmt.Sprintf("source-%d", i))
		if err := os.Mkdir(sourceTempDir, 0o700); err != nil {
			return Snapshot{}, fmt.Errorf("failed to create workspace for backup source %q: %w", named.name, err)
		}

		items, err := named.source.Backup(ctx, snapshotID, sourceTempDir, slices.Clone(existingItems))
		if err != nil {
			return Snapshot{}, fmt.Errorf("backup source %q failed: %w", named.name, err)
		}

		expectedNew := make(map[string]struct{})
		for _, item := range items {
			if err := validatePathComponent(item); err != nil {
				return Snapshot{}, fmt.Errorf("backup source %q returned invalid item name %q: %w", named.name, item, err)
			}
			if previous, exists := claimed[item]; exists {
				return Snapshot{}, fmt.Errorf("backup sources %q and %q both returned item %q", previous, named.name, item)
			}
			claimed[item] = named.name

			_, exists := existingSet[item]
			if !exists {
				expectedNew[item] = struct{}{}
				pending = append(pending, pendingItem{
					name:   item,
					path:   filepath.Join(sourceTempDir, item),
					source: named.name,
				})
			}

			snapshotItems = append(snapshotItems, item)
		}

		entries, err := os.ReadDir(sourceTempDir)
		if err != nil {
			return Snapshot{}, fmt.Errorf("failed to inspect workspace for backup source %q: %w", named.name, err)
		}

		staged := make(map[string]struct{}, len(entries))
		for _, entry := range entries {
			staged[entry.Name()] = struct{}{}
			if _, expected := expectedNew[entry.Name()]; !expected {
				if _, existing := existingSet[entry.Name()]; existing {
					return Snapshot{}, fmt.Errorf("backup source %q staged existing item %q", named.name, entry.Name())
				}
				return Snapshot{}, fmt.Errorf("backup source %q created unexpected item %q", named.name, entry.Name())
			}
		}
		for item := range expectedNew {
			if _, exists := staged[item]; !exists {
				return Snapshot{}, fmt.Errorf("backup source %q did not create new item %q", named.name, item)
			}
		}
	}

	for _, item := range pending {
		if err := validateItemDir(item.path); err != nil {
			return Snapshot{}, fmt.Errorf("backup source %q produced invalid item %q: %w", item.source, item.name, err)
		}
	}

	// All sources succeeded and all output is valid before the backend changes.
	for _, item := range pending {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if err := s.backend.PutItem(ctx, item.name, item.path); err != nil {
			return Snapshot{}, fmt.Errorf("failed to store item %q from backup source %q: %w", item.name, item.source, err)
		}
	}

	snapshot := Snapshot{
		ID:        snapshotID,
		CreatedAt: generator.NowISO8601(),
		Items:     sortedUnique(snapshotItems),
	}

	manifest, err := encodeManifest(snapshot)
	if err != nil {
		return Snapshot{}, err
	}
	if err := s.backend.PutSnapshot(ctx, snapshot.ID, manifest); err != nil {
		return Snapshot{}, fmt.Errorf("failed to store backup snapshot %q: %w", snapshot.ID, err)
	}

	return snapshot, nil
}

func (s *Service) copySources() []namedSource {
	s.sourcesMu.RLock()
	defer s.sourcesMu.RUnlock()
	return slices.Clone(s.sources)
}

func (s *Service) acquire(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) release() {
	<-s.gate
}

func validateItemDir(itemDir string) error {
	info, err := os.Lstat(itemDir)
	if err != nil {
		return fmt.Errorf("failed to inspect item directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("item must be a directory")
	}

	hasFile := false
	err = filepath.WalkDir(itemDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("item contains symbolic link %q", entry.Name())
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("item contains unsupported file %q", entry.Name())
		}
		hasFile = true
		return nil
	})
	if err != nil {
		return err
	}
	if !hasFile {
		return fmt.Errorf("item must contain at least one regular file")
	}
	return nil
}

func encodeManifest(snapshot Snapshot) ([]byte, error) {
	manifest := snapshotManifest{
		Version:  manifestVersion,
		Snapshot: snapshot,
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("failed to encode snapshot manifest: %w", err)
	}
	return data, nil
}

func decodeManifest(id string, data []byte) (Snapshot, error) {
	var manifest snapshotManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Snapshot{}, fmt.Errorf("failed to decode snapshot manifest %q: %w", id, err)
	}
	if manifest.Version != manifestVersion {
		return Snapshot{}, fmt.Errorf("snapshot manifest %q has unsupported version %d", id, manifest.Version)
	}
	if manifest.ID != id {
		return Snapshot{}, fmt.Errorf("snapshot manifest ID %q does not match %q", manifest.ID, id)
	}
	if manifest.CreatedAt == "" {
		return Snapshot{}, fmt.Errorf("snapshot manifest %q has no creation time", id)
	}
	if _, err := format.ISO8601ToTime(manifest.CreatedAt); err != nil {
		return Snapshot{}, fmt.Errorf("snapshot manifest %q has invalid creation time: %w", id, err)
	}

	seen := make(map[string]struct{}, len(manifest.Items))
	for _, item := range manifest.Items {
		if err := validatePathComponent(item); err != nil {
			return Snapshot{}, fmt.Errorf("snapshot manifest %q has invalid item %q: %w", id, item, err)
		}
		if _, exists := seen[item]; exists {
			return Snapshot{}, fmt.Errorf("snapshot manifest %q contains duplicate item %q", id, item)
		}
		seen[item] = struct{}{}
	}

	return manifest.Snapshot, nil
}

func (s *Service) listSnapshots(ctx context.Context) ([]Snapshot, error) {
	ids, err := s.backend.ListSnapshots(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list backup snapshots: %w", err)
	}
	ids = sortedUnique(ids)

	snapshots := make([]Snapshot, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := validatePathComponent(id); err != nil {
			return nil, fmt.Errorf("backend contains invalid snapshot ID %q: %w", id, err)
		}
		data, err := s.backend.GetSnapshot(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("failed to read backup snapshot %q: %w", id, err)
		}
		snapshot, err := decodeManifest(id, data)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}

	return sortedSnapshotsAsc(snapshots), nil
}

func sortedUnique(values []string) []string {
	result := slices.Clone(values)
	slices.Sort(result)
	return slices.Compact(result)
}

func (s *Service) ApplyRetentionCron(ctx context.Context) error {
	result, err := s.ApplyRetention(ctx)
	if err != nil {
		log.Errorf("Backup retention cron failed: %v", err)
		return err
	}

	log.Infof(
		"Backup retention kept %d snapshot(s), deleted %d snapshot(s) and %d item(s)",
		len(result.RetainedSnapshots),
		len(result.DeletedSnapshots),
		len(result.DeletedItems),
	)
	return nil
}

// ApplyRetention asks the configured policy which snapshots to keep, deletes
// the rest, and then removes items no longer referenced by any snapshot.
// Snapshot manifests are always deleted before their items so an interrupted
// run cannot leave a snapshot pointing at missing data.
func (s *Service) ApplyRetention(ctx context.Context) (RetentionResult, error) {
	var result RetentionResult

	if err := s.acquire(ctx); err != nil {
		return result, err
	}
	defer s.release()

	if s.policy == nil {
		return result, fmt.Errorf("no backup retention policy is configured")
	}

	snapshots, err := s.listSnapshots(ctx)
	if err != nil {
		return result, err
	}

	snapshotsToDelete := make(map[string]struct{})
	if len(snapshots) > 0 {
		toPolicy := cloneSnapshots(snapshots)
		keepIDs, err := s.policy.Retain(ctx, toPolicy)
		if err != nil {
			return result, fmt.Errorf("failed to evaluate backup retention policy: %w", err)
		}

		known := make(map[string]struct{}, len(snapshots))
		for _, snapshot := range snapshots {
			known[snapshot.ID] = struct{}{}
		}

		retain := make(map[string]struct{}, len(keepIDs)+1)
		for _, id := range keepIDs {
			if _, exists := known[id]; !exists {
				return result, fmt.Errorf("backup retention policy returned unknown snapshot ID %q", id)
			}
			retain[id] = struct{}{}
		}
		// Never let a policy, built-in or custom, delete the only remaining
		// point of recovery.
		retain[snapshots[len(snapshots)-1].ID] = struct{}{}

		for _, snapshot := range snapshots {
			if _, keep := retain[snapshot.ID]; !keep {
				snapshotsToDelete[snapshot.ID] = struct{}{}
			}
		}
	}

	for _, snapshot := range snapshots {
		if _, shouldDelete := snapshotsToDelete[snapshot.ID]; !shouldDelete {
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := s.backend.DeleteSnapshot(ctx, snapshot.ID); err != nil {
			return result, fmt.Errorf("failed to delete backup snapshot %q: %w", snapshot.ID, err)
		}
		result.DeletedSnapshots = append(result.DeletedSnapshots, snapshot.ID)
	}

	// Reload after manifest deletion so garbage collection only considers items
	// referenced by snapshots that actually remain.
	remaining, err := s.listSnapshots(ctx)
	if err != nil {
		return result, fmt.Errorf("failed to reload snapshots for cleanup: %w", err)
	}
	for _, snapshot := range remaining {
		result.RetainedSnapshots = append(result.RetainedSnapshots, snapshot.ID)
	}

	referenced := make(map[string]struct{})
	for _, snapshot := range remaining {
		for _, item := range snapshot.Items {
			referenced[item] = struct{}{}
		}
	}

	items, err := s.backend.ListItems(ctx)
	if err != nil {
		return result, fmt.Errorf("failed to list backup items for cleanup: %w", err)
	}

	var deleteErrors []error
	for _, item := range sortedUnique(items) {
		if err := ctx.Err(); err != nil {
			deleteErrors = append(deleteErrors, err)
			break
		}
		if _, inUse := referenced[item]; inUse {
			continue
		}
		if err := s.backend.DeleteItem(ctx, item); err != nil {
			deleteErrors = append(deleteErrors, fmt.Errorf("failed to delete unreferenced backup item %q: %w", item, err))
			continue
		}
		result.DeletedItems = append(result.DeletedItems, item)
	}

	return result, errors.Join(deleteErrors...)
}

func cloneSnapshots(snapshots []Snapshot) []Snapshot {
	result := make([]Snapshot, len(snapshots))
	for i, snapshot := range snapshots {
		result[i] = snapshot
		result[i].Items = slices.Clone(snapshot.Items)
	}
	return result
}
