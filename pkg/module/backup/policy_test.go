package backup

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestKeepLastPolicy(t *testing.T) {
	policy, err := NewKeepLastPolicy(2)
	if err != nil {
		t.Fatalf("NewKeepLastPolicy() error = %v", err)
	}

	snapshots := []Snapshot{
		{ID: "s4", CreatedAt: time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)},
		{ID: "s2", CreatedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)},
		{ID: "s3", CreatedAt: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)},
		{ID: "s1", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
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
		{ID: "jan15", CreatedAt: time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)},
		{ID: "jan14", CreatedAt: time.Date(2026, 1, 14, 12, 0, 0, 0, time.UTC)},
		{ID: "jan13", CreatedAt: time.Date(2026, 1, 13, 12, 0, 0, 0, time.UTC)},
		{ID: "jan11", CreatedAt: time.Date(2026, 1, 11, 12, 0, 0, 0, time.UTC)},
		{ID: "jan10", CreatedAt: time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)},
		{ID: "jan04", CreatedAt: time.Date(2026, 1, 4, 12, 0, 0, 0, time.UTC)},
		{ID: "dec31", CreatedAt: time.Date(2025, 12, 31, 12, 0, 0, 0, time.UTC)},
		{ID: "dec20", CreatedAt: time.Date(2025, 12, 20, 12, 0, 0, 0, time.UTC)},
		{ID: "nov15", CreatedAt: time.Date(2025, 11, 15, 12, 0, 0, 0, time.UTC)},
		{ID: "aug15", CreatedAt: time.Date(2025, 8, 15, 12, 0, 0, 0, time.UTC)},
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
		{ID: "jan01", CreatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)},
		{ID: "dec31", CreatedAt: time.Date(2025, 12, 31, 12, 0, 0, 0, time.UTC)},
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
		{ID: "newer", CreatedAt: old.AddDate(0, 0, 2)},
		{ID: "older", CreatedAt: old},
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
