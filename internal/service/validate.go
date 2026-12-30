package service

import (
	"errors"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// quarterOfMonth maps a month to its calendar quarter (Jan–Mar → 1 … Oct–Dec → 4).
func quarterOfMonth(m time.Month) int {
	return (int(m)-1)/3 + 1
}

// validateQuarter checks a quarter is in 1..4.
func validateQuarter(q int) error {
	if q < 1 || q > 4 {
		return validationf("targetQuarter must be between 1 and 4, got %d", q)
	}
	return nil
}

// validateDateInQuarter enforces the invariant that a target date, when set,
// falls inside the given quarter of the roadmap's year.
func validateDateInQuarter(date time.Time, quarter, year int) error {
	if date.Year() != year {
		return validationf("targetDate %s is not in the roadmap year %d", date.Format("2006-01-02"), year)
	}
	if got := quarterOfMonth(date.Month()); got != quarter {
		return validationf("targetDate %s falls in Q%d, not the target Q%d", date.Format("2006-01-02"), got, quarter)
	}
	return nil
}

// mapNotFound converts the store's not-found sentinel to the domain ErrNotFound,
// leaving every other error untouched.
func mapNotFound(err error) error {
	if errors.Is(err, store.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
