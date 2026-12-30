// Package models holds YIV's domain types and enums plus pure helpers. It
// depends on nothing else in the module (decisions/0009): no pgx, no HTTP.
package models

import "time"

// Status is an item's lifecycle state. Manual, encoded in the UI by ring
// shape (open → part-filled → filled), never colour alone.
type Status string

const (
	StatusPlanned    Status = "planned"
	StatusInProgress Status = "in_progress"
	StatusDone       Status = "done"
	StatusDropped    Status = "dropped"
)

// Valid reports whether s is one of the four known statuses.
func (s Status) Valid() bool {
	switch s {
	case StatusPlanned, StatusInProgress, StatusDone, StatusDropped:
		return true
	default:
		return false
	}
}

// UpdateKind tags a timeline entry: a user note, or an automatic change-log
// row written when an item moves, changes date, status, or fields.
type UpdateKind string

const (
	UpdateNote          UpdateKind = "note"
	UpdateStatusChange  UpdateKind = "status_change"
	UpdateQuarterChange UpdateKind = "quarter_change"
	UpdateDateChange    UpdateKind = "date_change"
	UpdateEdit          UpdateKind = "edit"
)

// Theme is one of the eight seeded, fixed classifications.
type Theme struct {
	ID        int
	Slug      string
	Name      string
	SortOrder int
}

// User is a GitHub OAuth identity. Name and AvatarURL are optional.
type User struct {
	ID          string
	GitHubID    int64
	GitHubLogin string
	Name        *string
	AvatarURL   *string
	CreatedAt   time.Time
}

// Roadmap is one user's plan for one calendar year.
type Roadmap struct {
	ID        string
	UserID    string
	Year      int
	CreatedAt time.Time
}

// Item is the core unit: a planned piece of work in a quarter. Theme,
// RoadmapYear and Updates are loaded associations — populated when the store
// reads the item for display, otherwise zero.
type Item struct {
	ID              string
	RoadmapID       string
	ThemeID         int
	Title           string
	Description     string
	Status          Status
	TargetQuarter   int
	OriginalQuarter int
	TargetDate      *time.Time
	SortOrder       int
	CreatedAt       time.Time
	UpdatedAt       time.Time

	// Loaded associations (not columns on roadmap_items).
	Theme       *Theme   // the item's theme, joined on read
	RoadmapYear int      // the owning roadmap's year, for date validation
	Updates     []Update // the item's timeline, newest last
}

// SlipDelta is how far the item has slipped: 0 none, >0 pushed later, <0
// pulled in early. It drives the correction mark.
func (i Item) SlipDelta() int { return i.TargetQuarter - i.OriginalQuarter }

// Slipped reports whether the target quarter differs from the original.
func (i Item) Slipped() bool { return i.TargetQuarter != i.OriginalQuarter }

// Update is one timeline entry: a dated note (marginalia) or a change-log row.
// FromValue/ToValue carry the before/after for change rows (nil for notes).
type Update struct {
	ID        string
	ItemID    string
	Kind      UpdateKind
	Body      string
	FromValue *string
	ToValue   *string
	CreatedAt time.Time
}
