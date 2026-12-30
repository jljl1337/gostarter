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
	if err := validatePathComponent(name); err != nil {
		return fmt.Errorf("invalid backup source name %q: %w", name, err)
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

// Backup creates a snapshot and then applies the configured retention policy.
func (s *Service) Backup(ctx context.Context) error {
	if _, err := s.CreateSnapshot(ctx); err != nil {
		return err
	}
	_, err := s.ApplyRetention(ctx)
	return err
}

// BackupCron is the logged cron variant of Backup.
func (s *Service) BackupCron(ctx context.Context) error {
	if err := s.CreateSnapshotCron(ctx); err != nil {
		return err
	}
	return s.ApplyRetentionCron(ctx)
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

type sourceState struct {
	named         namedSource
	existingItems []string
	existingSet   map[string]struct{}
}

type pendingItem struct {
	name   string
	path   string
	source string
}

type stagedItems struct {
	pending       []pendingItem
	snapshotItems []string
	sourceItems   map[string][]string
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

	states, err := s.loadSourceStates(ctx, sources)
	if err != nil {
		return Snapshot{}, err
	}

	snapshotID := s.newSnapshotID()
	if err := validatePathComponent(snapshotID); err != nil {
		return Snapshot{}, fmt.Errorf("invalid generated snapshot ID: %w", err)
	}

	var sourceTempDirs []string
	defer func() {
		s.cleanupTempDirs(sourceTempDirs)
	}()

	staged, err := s.stageAllSources(ctx, snapshotID, states, &sourceTempDirs)
	if err != nil {
		return Snapshot{}, err
	}

	if err := validatePendingItems(staged.pending); err != nil {
		return Snapshot{}, err
	}

	// All sources succeeded and all output is valid before the backend changes.
	if err := s.storePendingItems(ctx, staged.pending); err != nil {
		return Snapshot{}, err
	}

	snapshot := Snapshot{
		ID:        snapshotID,
		CreatedAt: generator.NowISO8601(),
		Items:     sortedUnique(staged.snapshotItems),
	}

	if err := s.writeSnapshotManifests(ctx, sources, snapshot, staged.sourceItems); err != nil {
		return Snapshot{}, err
	}

	return snapshot, nil
}

func (s *Service) loadSourceStates(ctx context.Context, sources []namedSource) ([]sourceState, error) {
	states := make([]sourceState, 0, len(sources))
	for _, named := range sources {
		existingItems, err := s.backend.ListItems(ctx, named.name)
		if err != nil {
			return nil, fmt.Errorf("failed to list existing backup items for source %q: %w", named.name, err)
		}
		existingItems = sortedUnique(existingItems)
		existingSet := make(map[string]struct{}, len(existingItems))
		for _, item := range existingItems {
			if err := validatePathComponent(item); err != nil {
				return nil, fmt.Errorf("backend source %q contains invalid item name %q: %w", named.name, item, err)
			}
			existingSet[item] = struct{}{}
		}
		states = append(states, sourceState{
			named:         named,
			existingItems: existingItems,
			existingSet:   existingSet,
		})
	}
	return states, nil
}

func (s *Service) stageAllSources(ctx context.Context, snapshotID string, states []sourceState, sourceTempDirs *[]string) (stagedItems, error) {
	if err := os.MkdirAll(s.tempRoot, 0o700); err != nil {
		return stagedItems{}, fmt.Errorf("failed to create backup temporary root: %w", err)
	}

	claimed := make(map[string]string)
	result := stagedItems{
		sourceItems: make(map[string][]string, len(states)),
	}

	for _, state := range states {
		if err := ctx.Err(); err != nil {
			return stagedItems{}, err
		}

		named := state.named
		sourceTempDir := filepath.Join(s.tempRoot, named.name)
		if err := os.RemoveAll(sourceTempDir); err != nil {
			return stagedItems{}, fmt.Errorf("failed to clear temp directory for backup source %q: %w", named.name, err)
		}
		if err := os.MkdirAll(sourceTempDir, 0o700); err != nil {
			return stagedItems{}, fmt.Errorf("failed to create temp directory for backup source %q: %w", named.name, err)
		}
		*sourceTempDirs = append(*sourceTempDirs, sourceTempDir)

		pending, items, err := s.stageSource(ctx, snapshotID, state, sourceTempDir, claimed)
		if err != nil {
			return stagedItems{}, err
		}

		result.pending = append(result.pending, pending...)
		result.snapshotItems = append(result.snapshotItems, items...)
		result.sourceItems[named.name] = append(result.sourceItems[named.name], items...)
	}

	return result, nil
}

func (s *Service) stageSource(ctx context.Context, snapshotID string, state sourceState, sourceTempDir string, claimed map[string]string) ([]pendingItem, []string, error) {
	named := state.named
	items, err := named.source.Backup(ctx, snapshotID, sourceTempDir, slices.Clone(state.existingItems))
	if err != nil {
		return nil, nil, fmt.Errorf("backup source %q failed: %w", named.name, err)
	}

	expectedNew := make(map[string]struct{})
	var (
		pending        []pendingItem
		validatedItems []string
	)
	for _, item := range items {
		if err := validatePathComponent(item); err != nil {
			return nil, nil, fmt.Errorf("backup source %q returned invalid item name %q: %w", named.name, item, err)
		}
		if previous, exists := claimed[item]; exists {
			return nil, nil, fmt.Errorf("backup sources %q and %q both returned item %q", previous, named.name, item)
		}
		claimed[item] = named.name

		if _, exists := state.existingSet[item]; !exists {
			expectedNew[item] = struct{}{}
			pending = append(pending, pendingItem{
				name:   item,
				path:   filepath.Join(sourceTempDir, item),
				source: named.name,
			})
		}

		validatedItems = append(validatedItems, item)
	}

	if err := verifyStagedEntries(named.name, sourceTempDir, state.existingSet, expectedNew); err != nil {
		return nil, nil, err
	}

	return pending, validatedItems, nil
}

func verifyStagedEntries(sourceName, sourceTempDir string, existingSet, expectedNew map[string]struct{}) error {
	entries, err := os.ReadDir(sourceTempDir)
	if err != nil {
		return fmt.Errorf("failed to inspect temp directory for backup source %q: %w", sourceName, err)
	}

	staged := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		staged[entry.Name()] = struct{}{}
		if _, expected := expectedNew[entry.Name()]; !expected {
			if _, existing := existingSet[entry.Name()]; existing {
				return fmt.Errorf("backup source %q staged existing item %q", sourceName, entry.Name())
			}
			return fmt.Errorf("backup source %q created unexpected item %q", sourceName, entry.Name())
		}
	}
	for item := range expectedNew {
		if _, exists := staged[item]; !exists {
			return fmt.Errorf("backup source %q did not create new item %q", sourceName, item)
		}
	}
	return nil
}

func validatePendingItems(pending []pendingItem) error {
	for _, item := range pending {
		if err := validateItemDir(item.path); err != nil {
			return fmt.Errorf("backup source %q produced invalid item %q: %w", item.source, item.name, err)
		}
	}
	return nil
}

func (s *Service) storePendingItems(ctx context.Context, pending []pendingItem) error {
	for _, item := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.backend.PutItem(ctx, item.source, item.name, item.path); err != nil {
			return fmt.Errorf("failed to store item %q from backup source %q: %w", item.name, item.source, err)
		}
	}
	return nil
}

func (s *Service) writeSnapshotManifests(ctx context.Context, sources []namedSource, snapshot Snapshot, sourceItems map[string][]string) error {
	var writtenSources []string
	for _, named := range sources {
		sourceSnapshot := Snapshot{
			ID:        snapshot.ID,
			CreatedAt: snapshot.CreatedAt,
			Items:     sortedUnique(sourceItems[named.name]),
		}
		manifest, err := encodeManifest(sourceSnapshot)
		if err != nil {
			return err
		}
		if err := s.backend.PutSnapshot(ctx, named.name, snapshot.ID, manifest); err != nil {
			s.rollbackSnapshotManifests(ctx, writtenSources, snapshot.ID)
			return fmt.Errorf("failed to store backup snapshot %q for source %q: %w", snapshot.ID, named.name, err)
		}
		writtenSources = append(writtenSources, named.name)
	}
	return nil
}

func (s *Service) rollbackSnapshotManifests(ctx context.Context, writtenSources []string, snapshotID string) {
	cleanupCtx := context.WithoutCancel(ctx)
	for _, written := range writtenSources {
		if cleanupErr := s.backend.DeleteSnapshot(cleanupCtx, written, snapshotID); cleanupErr != nil {
			log.Warnf("Failed to roll back backup snapshot %s for source %q: %v", snapshotID, written, cleanupErr)
		}
	}
}

func (s *Service) cleanupTempDirs(dirs []string) {
	for _, dir := range dirs {
		if err := os.RemoveAll(dir); err != nil {
			log.Warnf("Failed to remove backup source temp directory %s: %v", dir, err)
		}
	}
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

type snapshotRecord struct {
	Snapshot
	sourceItems map[string][]string
}

func (s *Service) listSnapshotRecords(ctx context.Context) ([]snapshotRecord, error) {
	sources := s.copySources()
	byID, err := s.loadSnapshotsByID(ctx, sources)
	if err != nil {
		return nil, err
	}

	records := make([]snapshotRecord, 0, len(byID))
	for id, snapshotsBySource := range byID {
		record, err := mergeSnapshotRecord(id, sources, snapshotsBySource)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}

	ordered := sortedSnapshotRecordsAsc(records)
	return ordered, nil
}

func (s *Service) loadSnapshotsByID(ctx context.Context, sources []namedSource) (map[string]map[string]Snapshot, error) {
	byID := make(map[string]map[string]Snapshot)
	for _, named := range sources {
		ids, err := s.backend.ListSnapshots(ctx, named.name)
		if err != nil {
			return nil, fmt.Errorf("failed to list backup snapshots for source %q: %w", named.name, err)
		}
		for _, id := range sortedUnique(ids) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := validatePathComponent(id); err != nil {
				return nil, fmt.Errorf("backend source %q contains invalid snapshot ID %q: %w", named.name, id, err)
			}
			data, err := s.backend.GetSnapshot(ctx, named.name, id)
			if err != nil {
				return nil, fmt.Errorf("failed to read backup snapshot %q for source %q: %w", id, named.name, err)
			}
			snapshot, err := decodeManifest(id, data)
			if err != nil {
				return nil, fmt.Errorf("source %q: %w", named.name, err)
			}
			if byID[id] == nil {
				byID[id] = make(map[string]Snapshot, len(sources))
			}
			byID[id][named.name] = snapshot
		}
	}
	return byID, nil
}

func mergeSnapshotRecord(id string, sources []namedSource, snapshotsBySource map[string]Snapshot) (snapshotRecord, error) {
	if len(snapshotsBySource) != len(sources) {
		for _, named := range sources {
			if _, exists := snapshotsBySource[named.name]; !exists {
				return snapshotRecord{}, fmt.Errorf("backup snapshot %q is missing for source %q", id, named.name)
			}
		}
	}

	var (
		createdAt   string
		items       []string
		sourceItems = make(map[string][]string, len(sources))
		itemSource  = make(map[string]string)
	)
	for _, named := range sources {
		snapshot := snapshotsBySource[named.name]
		if createdAt == "" {
			createdAt = snapshot.CreatedAt
		} else if snapshot.CreatedAt != createdAt {
			return snapshotRecord{}, fmt.Errorf("backup snapshot %q has inconsistent creation times across sources", id)
		}
		for _, item := range snapshot.Items {
			if previous, exists := itemSource[item]; exists {
				return snapshotRecord{}, fmt.Errorf("backup snapshot %q contains item %q in both source %q and %q", id, item, previous, named.name)
			}
			itemSource[item] = named.name
			items = append(items, item)
		}
		sourceItems[named.name] = slices.Clone(snapshot.Items)
	}

	return snapshotRecord{
		Snapshot: Snapshot{
			ID:        id,
			CreatedAt: createdAt,
			Items:     sortedUnique(items),
		},
		sourceItems: sourceItems,
	}, nil
}

func sortedSnapshotRecordsAsc(records []snapshotRecord) []snapshotRecord {
	ordered := slices.Clone(records)
	slices.SortFunc(ordered, func(a, b snapshotRecord) int {
		if c := strings.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return ordered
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

	records, err := s.listSnapshotRecords(ctx)
	if err != nil {
		return result, err
	}

	sources := s.copySources()
	snapshots := make([]Snapshot, len(records))
	for i, record := range records {
		snapshots[i] = record.Snapshot
	}

	snapshotsToDelete, err := s.selectSnapshotsToDelete(ctx, snapshots)
	if err != nil {
		return result, err
	}

	deletedSnapshots, err := s.deleteSnapshotManifests(ctx, sources, snapshots, snapshotsToDelete)
	result.DeletedSnapshots = append(result.DeletedSnapshots, deletedSnapshots...)
	if err != nil {
		return result, err
	}

	// Reload after manifest deletion so garbage collection only considers items
	// referenced by snapshots that actually remain.
	remaining, err := s.listSnapshotRecords(ctx)
	if err != nil {
		return result, fmt.Errorf("failed to reload snapshots for cleanup: %w", err)
	}
	referenced, retainedSnapshots := buildRetainedReferences(remaining, len(sources))
	result.RetainedSnapshots = append(result.RetainedSnapshots, retainedSnapshots...)

	deletedItems, err := s.deleteUnreferencedItems(ctx, sources, referenced)
	result.DeletedItems = append(result.DeletedItems, deletedItems...)
	if err != nil {
		return result, err
	}

	return result, nil
}

func (s *Service) selectSnapshotsToDelete(ctx context.Context, snapshots []Snapshot) (map[string]struct{}, error) {
	snapshotsToDelete := make(map[string]struct{})
	if len(snapshots) == 0 {
		return snapshotsToDelete, nil
	}

	toPolicy := cloneSnapshots(snapshots)
	keepIDs, err := s.policy.Retain(ctx, toPolicy)
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate backup retention policy: %w", err)
	}

	known := make(map[string]struct{}, len(snapshots))
	for _, snapshot := range snapshots {
		known[snapshot.ID] = struct{}{}
	}

	retain := make(map[string]struct{}, len(keepIDs)+1)
	for _, id := range keepIDs {
		if _, exists := known[id]; !exists {
			return nil, fmt.Errorf("backup retention policy returned unknown snapshot ID %q", id)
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

	return snapshotsToDelete, nil
}

func (s *Service) deleteSnapshotManifests(ctx context.Context, sources []namedSource, snapshots []Snapshot, snapshotsToDelete map[string]struct{}) ([]string, error) {
	var deleted []string
	for _, snapshot := range snapshots {
		if _, shouldDelete := snapshotsToDelete[snapshot.ID]; !shouldDelete {
			continue
		}
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		for _, named := range sources {
			if err := s.backend.DeleteSnapshot(ctx, named.name, snapshot.ID); err != nil {
				return deleted, fmt.Errorf("failed to delete backup snapshot %q for source %q: %w", snapshot.ID, named.name, err)
			}
		}
		deleted = append(deleted, snapshot.ID)
	}
	return deleted, nil
}

func buildRetainedReferences(records []snapshotRecord, sourceCount int) (map[string]map[string]struct{}, []string) {
	referenced := make(map[string]map[string]struct{}, sourceCount)
	retained := make([]string, 0, len(records))
	for _, record := range records {
		retained = append(retained, record.ID)
		for source, items := range record.sourceItems {
			if referenced[source] == nil {
				referenced[source] = make(map[string]struct{}, len(items))
			}
			for _, item := range items {
				referenced[source][item] = struct{}{}
			}
		}
	}
	return referenced, retained
}

func (s *Service) deleteUnreferencedItems(ctx context.Context, sources []namedSource, referenced map[string]map[string]struct{}) ([]string, error) {
	var (
		deleted      []string
		deleteErrors []error
	)
	for _, named := range sources {
		items, err := s.backend.ListItems(ctx, named.name)
		if err != nil {
			return deleted, fmt.Errorf("failed to list backup items for cleanup for source %q: %w", named.name, err)
		}
		for _, item := range sortedUnique(items) {
			if err := ctx.Err(); err != nil {
				deleteErrors = append(deleteErrors, err)
				break
			}
			if _, inUse := referenced[named.name][item]; inUse {
				continue
			}
			if err := s.backend.DeleteItem(ctx, named.name, item); err != nil {
				deleteErrors = append(deleteErrors, fmt.Errorf("failed to delete unreferenced backup item %q for source %q: %w", item, named.name, err))
				continue
			}
			deleted = append(deleted, item)
		}
		if ctx.Err() != nil {
			break
		}
	}

	return deleted, errors.Join(deleteErrors...)
}

func cloneSnapshots(snapshots []Snapshot) []Snapshot {
	result := make([]Snapshot, len(snapshots))
	for i, snapshot := range snapshots {
		result[i] = snapshot
		result[i].Items = slices.Clone(snapshot.Items)
	}
	return result
}
