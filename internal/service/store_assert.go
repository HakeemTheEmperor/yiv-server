package service

import "github.com/HakeemTheEmperor/yiv-server/internal/store"

// The concrete store must satisfy the narrow service interfaces. These fail to
// compile if a signature drifts out of step.
var (
	_ ItemStore    = (*store.PostgresStore)(nil)
	_ RoadmapStore = (*store.PostgresStore)(nil)
	_ UserStore    = (*store.PostgresStore)(nil)
	_ RecordStore     = (*store.PostgresStore)(nil)
	_ EditionStore    = (*store.PostgresStore)(nil)
	_ AttachmentStore = (*store.PostgresStore)(nil)
	_ ConnectionStore = (*store.PostgresStore)(nil)
	_ SyncStore       = (*store.PostgresStore)(nil)
)
