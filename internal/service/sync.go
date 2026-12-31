package service

import (
	"context"
	"errors"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/github"
	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// syncCooldown is the minimum gap between two syncs for one user, so a mashed
// button can't hammer GitHub (decisions/0017).
const syncCooldown = 60 * time.Second

// SyncStore is the slice of the store SyncService needs: resolve the edition,
// look a synced PR up by (repo, prNumber), insert a new record, and refresh an
// existing one's GitHub-owned fields.
type SyncStore interface {
	GetRoadmap(ctx context.Context, db store.DBTX, userID string, year int) (*models.Roadmap, error)
	GetContributionByPR(ctx context.Context, db store.DBTX, userID, repo string, prNumber int) (*models.Record, error)
	InsertRecord(ctx context.Context, db store.DBTX, re *models.Record) (*models.Record, error)
	RefreshContribution(ctx context.Context, db store.DBTX, id, title string, url *string, occurredOn time.Time, details map[string]any) error
}

// PullRequestSource fetches a user's pull-request contributions for a year.
// *github.Client satisfies it; tests use a fake.
type PullRequestSource interface {
	FetchPullRequests(ctx context.Context, token string, year int) ([]github.PRContribution, error)
}

// SyncService pulls a year's pull requests from GitHub and upserts them as
// github-source records (decisions/0017). It is caller-agnostic: the API button
// drives it now, a scheduler could later. The sync logic never deletes and
// never touches manual rows.
type SyncService struct {
	store    SyncStore
	conns    *ConnectionService
	prs      PullRequestSource
	db       store.DBTX
	now      func() time.Time
	cooldown time.Duration
}

// NewSyncService wires the service to a store, the connection service (token +
// sync bookkeeping), and a pull-request source.
func NewSyncService(st SyncStore, conns *ConnectionService, prs PullRequestSource, db store.DBTX) *SyncService {
	return &SyncService{store: st, conns: conns, prs: prs, db: db, now: time.Now, cooldown: syncCooldown}
}

// SyncResult summarises one sync run.
type SyncResult struct {
	Added   int
	Updated int
	Skipped int
}

// SyncYear syncs the viewed year's pull requests. The edition must already
// exist (sync never creates one). It enforces a per-user cooldown, requires a
// live connection, and records the outcome on the connection. A GitHub 401
// marks the connection needs-reconnect.
func (s *SyncService) SyncYear(ctx context.Context, userID string, year int) (*SyncResult, error) {
	// The edition must exist — you sync a year you are already viewing. This is
	// not window-capped, so a past, sealed edition still syncs (decisions/0013).
	roadmap, err := s.store.GetRoadmap(ctx, s.db, userID, year)
	if err != nil {
		return nil, mapNotFound(err)
	}

	// A live connection is required; cooldown guards the rate.
	status, err := s.conns.Status(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !status.Connected {
		return nil, reconnectf("connect GitHub before syncing")
	}
	if status.LastSyncedAt != nil && s.now().Sub(*status.LastSyncedAt) < s.cooldown {
		return nil, cooldownf("synced too recently; try again in a moment")
	}

	token, err := s.conns.Token(ctx, userID)
	if err != nil {
		return nil, err
	}

	prs, err := s.prs.FetchPullRequests(ctx, token, year)
	if err != nil {
		if errors.Is(err, github.ErrUnauthorized) {
			_ = s.conns.MarkSyncError(ctx, userID, "github rejected the token (401)")
			return nil, reconnectf("github rejected the token; reconnect")
		}
		_ = s.conns.MarkSyncError(ctx, userID, err.Error())
		return nil, err
	}

	var res SyncResult
	for _, pr := range prs {
		if pr.Repo == "" || pr.Number == 0 {
			res.Skipped++
			continue
		}
		changed, inserted, err := s.upsertPR(ctx, userID, roadmap.ID, pr)
		if err != nil {
			_ = s.conns.MarkSyncError(ctx, userID, err.Error())
			return nil, err
		}
		switch {
		case inserted:
			res.Added++
		case changed:
			res.Updated++
		default:
			res.Skipped++
		}
	}

	if err := s.conns.MarkSynced(ctx, userID, s.now()); err != nil {
		return nil, err
	}
	return &res, nil
}

// upsertPR inserts a new synced record for pr, or refreshes an existing one's
// GitHub-owned fields (leaving user additions intact). It reports whether the
// row changed and whether it was freshly inserted.
func (s *SyncService) upsertPR(ctx context.Context, userID, roadmapID string, pr github.PRContribution) (changed, inserted bool, err error) {
	occurredOn := occurredOnFor(pr)
	url := pr.URL
	details := map[string]any{"repo": pr.Repo, "prNumber": pr.Number, "state": pr.State}

	existing, err := s.store.GetContributionByPR(ctx, s.db, userID, pr.Repo, pr.Number)
	if errors.Is(err, store.ErrNoRows) {
		if _, err := s.store.InsertRecord(ctx, s.db, &models.Record{
			RoadmapID:  roadmapID,
			Kind:       models.RecordContribution,
			Title:      pr.Title,
			URL:        &url,
			OccurredOn: occurredOn,
			Source:     models.SourceGitHub,
			Details:    details,
		}); err != nil {
			return false, false, err
		}
		return true, true, nil
	}
	if err != nil {
		return false, false, err
	}

	// Already present: refresh only if a GitHub-owned field actually changed.
	if !contributionChanged(existing, pr, occurredOn) {
		return false, false, nil
	}
	if err := s.store.RefreshContribution(ctx, s.db, existing.ID, pr.Title, &url, occurredOn, details); err != nil {
		return false, false, err
	}
	return true, false, nil
}

// occurredOnFor is the date rule: the merge date for a merged PR, else the
// created date (decisions/0017).
func occurredOnFor(pr github.PRContribution) time.Time {
	if pr.State == "merged" && pr.MergedAt != nil {
		return *pr.MergedAt
	}
	return pr.CreatedAt
}

// contributionChanged reports whether any GitHub-owned field differs from the
// stored record, so an unchanged PR is skipped rather than rewritten.
func contributionChanged(existing *models.Record, pr github.PRContribution, occurredOn time.Time) bool {
	if existing.Title != pr.Title {
		return true
	}
	if existing.URL == nil || *existing.URL != pr.URL {
		return true
	}
	// occurred_on is a date column, so compare by calendar day (UTC), not the
	// full timestamp — otherwise a stored midnight date never equals a PR's
	// timestamped created/merged moment and every re-sync looks "changed".
	if !sameDate(existing.OccurredOn, occurredOn) {
		return true
	}
	state, _ := existing.Details["state"].(string)
	return state != pr.State
}

// sameDate reports whether a and b fall on the same UTC calendar day.
func sameDate(a, b time.Time) bool {
	ay, am, ad := a.UTC().Date()
	by, bm, bd := b.UTC().Date()
	return ay == by && am == bm && ad == bd
}
