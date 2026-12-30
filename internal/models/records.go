package models

import "time"

// RecordKind is what a record documents: a job, an open-source contribution,
// or a project built. One table, kind-specific extras in Details (decisions/0010).
type RecordKind string

const (
	RecordJob          RecordKind = "job"
	RecordContribution RecordKind = "contribution"
	RecordProject      RecordKind = "project"
)

// Valid reports whether k is one of the three known kinds.
func (k RecordKind) Valid() bool {
	switch k {
	case RecordJob, RecordContribution, RecordProject:
		return true
	default:
		return false
	}
}

// RecordSource is where a record came from: entered by hand, or synced from
// GitHub (v1.5). Manual is the default.
type RecordSource string

const (
	SourceManual RecordSource = "manual"
	SourceGitHub RecordSource = "github"
)

// Valid reports whether s is one of the known sources.
func (s RecordSource) Valid() bool {
	switch s {
	case SourceManual, SourceGitHub:
		return true
	default:
		return false
	}
}

// Record is one entry in the chronological journal, hung off a roadmap (the
// user+year spine). OccurredOn is the sort key; EndedOn is only for ranges.
// Theme and RoadmapYear are loaded associations, populated on read.
type Record struct {
	ID            string
	RoadmapID     string
	Kind          RecordKind
	Title         string
	Description   string
	ThemeID       *int           // optional tag/filter (not required, unlike items)
	URL           *string        // optional canonical link
	OccurredOn    time.Time      // date; the journal's sort key
	EndedOn       *time.Time      // date; ranges only
	Source        RecordSource   // manual | github
	RoadmapItemID *string        // "fulfils" a plan item — the bridge to the wrapped
	Details       map[string]any // kind-specific extras (job/contribution/project)
	CreatedAt     time.Time
	UpdatedAt     time.Time

	// Loaded associations (not columns on records).
	Theme       *Theme       // the record's theme, if any, joined on read
	RoadmapYear int          // the owning roadmap's year
	Attachments []Attachment // the record's images, in sort order
}

// Attachment is one image belonging to a record. StorageKey addresses the blob
// in whichever backend is configured (local path key or S3/R2 object key,
// decisions/0011); the rest is metadata captured on upload.
type Attachment struct {
	ID          string
	RecordID    string
	StorageKey  string
	ContentType string
	ByteSize    int
	Width       *int
	Height      *int
	SortOrder   int
	CreatedAt   time.Time
}
