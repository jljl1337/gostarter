package backup

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jljl1337/gostarter/pkg/format"
)

// KeepLastPolicy retains the N newest snapshots.
type KeepLastPolicy struct {
	count int
}

// NewKeepLastPolicy creates a policy that retains the count newest snapshots.
func NewKeepLastPolicy(count int) (*KeepLastPolicy, error) {
	if count <= 0 {
		return nil, fmt.Errorf("keep-last snapshot count must be positive")
	}
	return &KeepLastPolicy{count: count}, nil
}

func (p *KeepLastPolicy) Retain(ctx context.Context, snapshots []Snapshot) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ordered := sortedSnapshotsDesc(snapshots)
	limit := min(p.count, len(ordered))
	retained := make([]string, 0, limit)
	for _, snapshot := range ordered[:limit] {
		retained = append(retained, snapshot.ID)
	}
	return retained, nil
}

// GFSPolicy implements grandfather-father-son retention with daily, weekly,
// and monthly tiers. A zero count disables that tier.
type GFSPolicy struct {
	daily   int
	weekly  int
	monthly int
}

// NewGFSPolicy creates a grandfather-father-son retention policy.
func NewGFSPolicy(daily, weekly, monthly int) (*GFSPolicy, error) {
	if daily < 0 || weekly < 0 || monthly < 0 {
		return nil, fmt.Errorf("GFS snapshot counts cannot be negative")
	}
	if daily == 0 && weekly == 0 && monthly == 0 {
		return nil, fmt.Errorf("at least one GFS snapshot count must be positive")
	}
	return &GFSPolicy{daily: daily, weekly: weekly, monthly: monthly}, nil
}

func (p *GFSPolicy) Retain(ctx context.Context, snapshots []Snapshot) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ordered := sortedSnapshotsDesc(snapshots)
	orderedTimes := make([]time.Time, len(ordered))
	for i, snapshot := range ordered {
		createdAt, err := format.ISO8601ToTime(snapshot.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("snapshot %q has invalid creation time: %w", snapshot.ID, err)
		}
		orderedTimes[i] = createdAt
	}

	retained := make(map[string]struct{})

	tiers := []struct {
		count int
		key   func(time.Time) string
	}{
		{count: p.daily, key: func(t time.Time) string { return t.UTC().Format("2006-01-02") }},
		{count: p.weekly, key: func(t time.Time) string {
			year, week := t.UTC().ISOWeek()
			return fmt.Sprintf("%04d-W%02d", year, week)
		}},
		{count: p.monthly, key: func(t time.Time) string { return t.UTC().Format("2006-01") }},
	}

	for _, tier := range tiers {
		if tier.count == 0 {
			continue
		}

		periods := make(map[string]struct{}, tier.count)
		for i, snapshot := range ordered {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if len(periods) >= tier.count {
				break
			}

			period := tier.key(orderedTimes[i])
			if _, exists := periods[period]; exists {
				continue
			}

			periods[period] = struct{}{}
			retained[snapshot.ID] = struct{}{}
		}
	}

	result := make([]string, 0, len(retained))
	for _, snapshot := range sortedSnapshotsAsc(snapshots) {
		if _, ok := retained[snapshot.ID]; ok {
			result = append(result, snapshot.ID)
		}
	}
	return result, nil
}

func sortedSnapshotsAsc(snapshots []Snapshot) []Snapshot {
	ordered := slices.Clone(snapshots)
	slices.SortFunc(ordered, func(a, b Snapshot) int {
		if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return ordered
}

func sortedSnapshotsDesc(snapshots []Snapshot) []Snapshot {
	ordered := sortedSnapshotsAsc(snapshots)
	slices.Reverse(ordered)
	return ordered
}
