package regions

import (
	"testing"
	"time"

	"github.com/uDa4a100/claude-cage/internal/config"
)

func TestNextResetDublin(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Dublin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 13, 23, 30, 0, 0, time.UTC)
	next, err := NextReset(now, loc, "00:00")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 14, 0, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("got %v want %v", next, want)
	}
	if got := next.Sub(now); got != 30*time.Minute {
		t.Fatalf("until = %v, want 30m", got)
	}
}

func TestNextResetPastMidnight(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Minsk")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 0, 5, 0, 0, loc)
	next, err := NextReset(now, loc, "00:00")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 6, 2, 0, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("got %v want %v", next, want)
	}
}

func TestEarliestReset(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	rs := []config.Region{
		{ID: "ie", TZ: "Europe/Dublin", ResetAt: "00:00"},
		{ID: "us", TZ: "America/New_York", ResetAt: "00:00"},
		{ID: "home", TZ: "Europe/Minsk", ResetAt: "00:00"},
	}
	best, _, err := EarliestReset(now, rs)
	if err != nil {
		t.Fatal(err)
	}
	if best.ID != "home" {
		t.Fatalf("earliest = %q, want home (UTC+3 midnight = 21:00 UTC, before ie/us)", best.ID)
	}
}
