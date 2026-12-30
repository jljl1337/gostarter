package backup

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jljl1337/gostarter/pkg/format"
)

func TestKeepLastPolicy(t *testing.T) {
	policy, err := NewKeepLastPolicy(2)
	if err != nil {
		t.Fatalf("NewKeepLastPolicy() error = %v", err)
	}

	snapshots := []Snapshot{
		{ID: "s4", CreatedAt: "2026-01-04T00:00:00.000Z"},
		{ID: "s2", CreatedAt: "2026-01-02T00:00:00.000Z"},
		{ID: "s3", CreatedAt: "2026-01-03T00:00:00.000Z"},
		{ID: "s1", CreatedAt: "2026-01-01T00:00:00.000Z"},
	}

	got, err := policy.Retain(context.Background(), snapshots)
	if err != nil {
		t.Fatalf("Retain() error = %v", err)
	}
	want := []string{"s4", "s3"}
	if !slices.Equal(got, want) {
		t.Fatalf("Retain() = %v, want %v", got, want)
	}
}

func TestKeepLastPolicyRejectsInvalidCount(t *testing.T) {
	for _, count := range []int{0, -1} {
		if _, err := NewKeepLastPolicy(count); err == nil {
			t.Errorf("NewKeepLastPolicy(%d) error = nil, want error", count)
		}
	}
}

func TestGFSPolicy(t *testing.T) {
	policy, err := NewGFSPolicy(2, 2, 3)
	if err != nil {
		t.Fatalf("NewGFSPolicy() error = %v", err)
	}

	snapshots := []Snapshot{
		{ID: "jan15", CreatedAt: "2026-01-15T12:00:00.000Z"},
		{ID: "jan14", CreatedAt: "2026-01-14T12:00:00.000Z"},
		{ID: "jan13", CreatedAt: "2026-01-13T12:00:00.000Z"},
		{ID: "jan11", CreatedAt: "2026-01-11T12:00:00.000Z"},
		{ID: "jan10", CreatedAt: "2026-01-10T12:00:00.000Z"},
		{ID: "jan04", CreatedAt: "2026-01-04T12:00:00.000Z"},
		{ID: "dec31", CreatedAt: "2025-12-31T12:00:00.000Z"},
		{ID: "dec20", CreatedAt: "2025-12-20T12:00:00.000Z"},
		{ID: "nov15", CreatedAt: "2025-11-15T12:00:00.000Z"},
		{ID: "aug15", CreatedAt: "2025-08-15T12:00:00.000Z"},
	}

	got, err := policy.Retain(context.Background(), snapshots)
	if err != nil {
		t.Fatalf("Retain() error = %v", err)
	}

	// Daily: Jan 15 and Jan 14. Weekly: Jan 15 (week 3) and Jan 11
	// (week 2). Monthly: Jan 2026, Dec 2025, and Nov 2025.
	want := []string{"jan11", "jan14", "jan15", "dec31", "nov15"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("Retain() = %v, want %v", got, want)
	}
}

func TestGFSPolicyUsesISOWeeks(t *testing.T) {
	policy, err := NewGFSPolicy(0, 1, 0)
	if err != nil {
		t.Fatalf("NewGFSPolicy() error = %v", err)
	}

	// Both dates are in ISO week 2026-W01 even though they are in different
	// calendar years and months.
	snapshots := []Snapshot{
		{ID: "jan01", CreatedAt: "2026-01-01T12:00:00.000Z"},
		{ID: "dec31", CreatedAt: "2025-12-31T12:00:00.000Z"},
	}

	got, err := policy.Retain(context.Background(), snapshots)
	if err != nil {
		t.Fatalf("Retain() error = %v", err)
	}
	want := []string{"jan01"}
	if !slices.Equal(got, want) {
		t.Fatalf("Retain() = %v, want %v", got, want)
	}
}

func TestGFSPolicyAnchorsToNewestSnapshot(t *testing.T) {
	policy, err := NewGFSPolicy(1, 0, 0)
	if err != nil {
		t.Fatalf("NewGFSPolicy() error = %v", err)
	}

	old := time.Now().AddDate(-10, 0, 0)
	snapshots := []Snapshot{
		{ID: "newer", CreatedAt: format.TimeToISO8601(old.AddDate(0, 0, 2))},
		{ID: "older", CreatedAt: format.TimeToISO8601(old)},
	}

	got, err := policy.Retain(context.Background(), snapshots)
	if err != nil {
		t.Fatalf("Retain() error = %v", err)
	}
	want := []string{"newer"}
	if !slices.Equal(got, want) {
		t.Fatalf("Retain() = %v, want %v", got, want)
	}
}

func TestGFSPolicyValidation(t *testing.T) {
	for _, counts := range [][3]int{
		{0, 0, 0},
		{-1, 1, 1},
		{1, -1, 1},
		{1, 1, -1},
	} {
		if _, err := NewGFSPolicy(counts[0], counts[1], counts[2]); err == nil {
			t.Errorf("NewGFSPolicy(%v) error = nil, want error", counts)
		}
	}
}
