package regions

import (
	"fmt"
	"time"

	"github.com/uDa4a100/claude-cage/internal/config"
)

type Info struct {
	Region   config.Region
	Local    time.Time
	Next     time.Time
	Until    time.Duration
	Location *time.Location
}

func Location(r config.Region) (*time.Location, error) {
	return time.LoadLocation(r.TZ)
}

func NextReset(now time.Time, loc *time.Location, resetAt string) (time.Time, error) {
	h, m, err := config.ParseHHMM(resetAt)
	if err != nil {
		return time.Time{}, err
	}
	local := now.In(loc)
	t := time.Date(local.Year(), local.Month(), local.Day(), h, m, 0, 0, loc)
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t, nil
}

func Describe(r config.Region, now time.Time) (Info, error) {
	loc, err := Location(r)
	if err != nil {
		return Info{}, err
	}
	next, err := NextReset(now, loc, r.ResetAt)
	if err != nil {
		return Info{}, err
	}
	return Info{
		Region:   r,
		Local:    now.In(loc),
		Next:     next,
		Until:    next.Sub(now),
		Location: loc,
	}, nil
}

func (i Info) String() string {
	return fmt.Sprintf("%-6s %-18s %s  next reset %s (in %s)",
		i.Region.ID,
		i.Region.Name,
		i.Local.Format("2006-01-02 15:04 MST"),
		i.Next.Format("2006-01-02 15:04 MST"),
		roundDuration(i.Until),
	)
}

func roundDuration(d time.Duration) string {
	if d < time.Minute {
		return d.Round(time.Second).String()
	}
	return d.Round(time.Minute).String()
}

// EarliestReset returns the region whose next reset comes first.
func EarliestReset(now time.Time, rs []config.Region) (config.Region, time.Time, error) {
	var best config.Region
	var bestAt time.Time
	for _, r := range rs {
		info, err := Describe(r, now)
		if err != nil {
			return config.Region{}, time.Time{}, err
		}
		if bestAt.IsZero() || info.Next.Before(bestAt) {
			best, bestAt = r, info.Next
		}
	}
	if bestAt.IsZero() {
		return config.Region{}, time.Time{}, fmt.Errorf("no regions")
	}
	return best, bestAt, nil
}
