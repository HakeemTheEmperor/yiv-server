package models

import "time"

// EditionState is a year's lifecycle, derived from the clock — no stored flag
// (decisions/0013). A live or grace edition is fully editable; a sealed one
// freezes the plan (roadmap items + their updates), while records stay
// append-only.
type EditionState string

const (
	EditionLive   EditionState = "live"
	EditionGrace  EditionState = "grace"
	EditionSealed EditionState = "sealed"
)

// graceDays is how long after Jan 1 a just-closed year stays editable.
const graceDays = 30

// graceEnd is the instant the grace window closes: graceDays after Jan 1 of
// curYear, in UTC.
func graceEnd(curYear int) time.Time {
	return time.Date(curYear, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, graceDays)
}

// StateFor derives an edition's state: the current year (or any future
// planning year) is live; a past year is grace until graceEnd(curYear), then
// sealed.
func StateFor(year, curYear int, now time.Time) EditionState {
	switch {
	case year >= curYear:
		return EditionLive
	case now.Before(graceEnd(curYear)):
		return EditionGrace
	default:
		return EditionSealed
	}
}

// Edition is one roadmap year plus its derived lifecycle state — the unit the
// year switcher and picker show (decisions/0012, 0013).
type Edition struct {
	ID        string
	Year      int
	CreatedAt time.Time
	State     EditionState
}
