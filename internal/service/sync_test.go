package service

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/github"
	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// fakeSyncStore holds one roadmap and a set of records in memory.
type fakeSyncStore struct {
	roadmap *models.Roadmap
	recs    []*models.Record
	seq     int
}

func (f *fakeSyncStore) GetRoadmap(_ context.Context, _ store.DBTX, _ string, year int) (*models.Roadmap, error) {
	if f.roadmap == nil || f.roadmap.Year != year {
		return nil, store.ErrNoRows
	}
	cp := *f.roadmap
	return &cp, nil
}

func (f *fakeSyncStore) GetContributionByPR(_ context.Context, _ store.DBTX, _, repo string, prNumber int) (*models.Record, error) {
	for _, r := range f.recs {
		if r.Source != models.SourceGitHub || r.Kind != models.RecordContribution {
			continue
		}
		if detailStr(r.Details, "repo") == repo && detailNum(r.Details, "prNumber") == prNumber {
			cp := *r
			return &cp, nil
		}
	}
	return nil, store.ErrNoRows
}

func (f *fakeSyncStore) InsertRecord(_ context.Context, _ store.DBTX, re *models.Record) (*models.Record, error) {
	f.seq++
	cp := *re
	cp.ID = "rec-" + strconv.Itoa(f.seq)
	cp.CreatedAt = time.Now()
	cp.UpdatedAt = cp.CreatedAt
	f.recs = append(f.recs, &cp)
	out := cp
	return &out, nil
}

func (f *fakeSyncStore) RefreshContribution(_ context.Context, _ store.DBTX, id, title string, url *string, occurredOn time.Time, details map[string]any) error {
	for _, r := range f.recs {
		if r.ID == id && r.Source == models.SourceGitHub {
			r.Title = title
			r.URL = url
			r.OccurredOn = occurredOn
			r.Details = details
			r.UpdatedAt = time.Now()
			return nil
		}
	}
	return store.ErrNoRows
}

func (f *fakeSyncStore) find(id string) *models.Record {
	for _, r := range f.recs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func detailStr(d map[string]any, k string) string { s, _ := d[k].(string); return s }
func detailNum(d map[string]any, k string) int {
	switch v := d[k].(type) {
	case int:
		return v
	case float64:
		return int(v)
	default:
		return 0
	}
}

// fakePRSource returns canned pull requests (or an error) for the sync service.
type fakePRSource struct {
	prs []github.PRContribution
	err error
}

func (f *fakePRSource) FetchPullRequests(_ context.Context, _ string, _ int) ([]github.PRContribution, error) {
	return f.prs, f.err
}

// newSyncFixture wires a SyncService over fakes, with a connected user.
func newSyncFixture(t *testing.T, src *fakePRSource) (*SyncService, *fakeSyncStore, *ConnectionService) {
	t.Helper()
	st := &fakeSyncStore{roadmap: &models.Roadmap{ID: "rm-1", UserID: "u", Year: 2027}}
	conns := NewConnectionService(&fakeConnectionStore{}, nil, testKey(t), nil)
	if err := conns.Connect(context.Background(), "u", "tok", "octocat", "read:user"); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return NewSyncService(st, conns, src, nil), st, conns
}

func mergedDate() time.Time  { return time.Date(2027, 2, 3, 12, 0, 0, 0, time.UTC) }
func createdDate() time.Time { return time.Date(2027, 2, 1, 10, 0, 0, 0, time.UTC) }

func TestSyncInsertsNewPR(t *testing.T) {
	md := mergedDate()
	src := &fakePRSource{prs: []github.PRContribution{{
		Repo: "octo/repo", Number: 7, Title: "Fix bug", URL: "https://gh/pr/7",
		State: "merged", CreatedAt: createdDate(), MergedAt: &md,
	}}}
	svc, st, _ := newSyncFixture(t, src)

	res, err := svc.SyncYear(context.Background(), "u", 2027)
	if err != nil {
		t.Fatalf("SyncYear: %v", err)
	}
	if res.Added != 1 || res.Updated != 0 {
		t.Fatalf("summary = %+v, want added 1", res)
	}
	if len(st.recs) != 1 {
		t.Fatalf("got %d records, want 1", len(st.recs))
	}
	rec := st.recs[0]
	if rec.Source != models.SourceGitHub || rec.Kind != models.RecordContribution {
		t.Fatalf("unexpected record kind/source: %+v", rec)
	}
	if !sameDate(rec.OccurredOn, md) {
		t.Fatalf("occurred_on = %v, want the merge date %v", rec.OccurredOn, md)
	}
	if detailStr(rec.Details, "state") != "merged" || rec.URL == nil || *rec.URL != "https://gh/pr/7" {
		t.Fatalf("unexpected details/url: %+v", rec)
	}
}

func TestSyncRefreshesAndPreservesUserFields(t *testing.T) {
	// A previously-synced open PR the user annotated with a description + image.
	svc, st, _ := newSyncFixture(t, &fakePRSource{})
	oldURL := "https://gh/pr/7"
	st.recs = append(st.recs, &models.Record{
		ID: "rec-seed", RoadmapID: "rm-1", Kind: models.RecordContribution,
		Title: "Fix bug (old title)", URL: &oldURL, OccurredOn: createdDate(),
		Source: models.SourceGitHub, Description: "my notes about this PR",
		Details:     map[string]any{"repo": "octo/repo", "prNumber": 7, "state": "open"},
		Attachments: []models.Attachment{{ID: "att-1", RecordID: "rec-seed"}},
	})

	// GitHub now reports it merged, with a new title and the merge date.
	md := mergedDate()
	svc.prs = &fakePRSource{prs: []github.PRContribution{{
		Repo: "octo/repo", Number: 7, Title: "Fix bug (final)", URL: oldURL,
		State: "merged", CreatedAt: createdDate(), MergedAt: &md,
	}}}

	res, err := svc.SyncYear(context.Background(), "u", 2027)
	if err != nil {
		t.Fatalf("SyncYear: %v", err)
	}
	if res.Updated != 1 || res.Added != 0 {
		t.Fatalf("summary = %+v, want updated 1", res)
	}
	rec := st.find("rec-seed")
	if detailStr(rec.Details, "state") != "merged" {
		t.Fatalf("state not refreshed: %+v", rec.Details)
	}
	if !sameDate(rec.OccurredOn, md) {
		t.Fatalf("occurred_on not moved to merge date: %v", rec.OccurredOn)
	}
	if rec.Title != "Fix bug (final)" {
		t.Fatalf("title not refreshed: %q", rec.Title)
	}
	if rec.Description != "my notes about this PR" {
		t.Fatalf("user description clobbered: %q", rec.Description)
	}
	if len(rec.Attachments) != 1 {
		t.Fatalf("user attachment lost: %+v", rec.Attachments)
	}
}

func TestSyncClosedUnmergedUpdatesStateNoneDeleted(t *testing.T) {
	svc, st, _ := newSyncFixture(t, &fakePRSource{})
	u := "https://gh/pr/7"
	st.recs = append(st.recs, &models.Record{
		ID: "rec-seed", RoadmapID: "rm-1", Kind: models.RecordContribution,
		Title: "Attempt", URL: &u, OccurredOn: createdDate(), Source: models.SourceGitHub,
		Details: map[string]any{"repo": "octo/repo", "prNumber": 7, "state": "open"},
	})

	svc.prs = &fakePRSource{prs: []github.PRContribution{{
		Repo: "octo/repo", Number: 7, Title: "Attempt", URL: u,
		State: "closed", CreatedAt: createdDate(),
	}}}

	res, err := svc.SyncYear(context.Background(), "u", 2027)
	if err != nil {
		t.Fatalf("SyncYear: %v", err)
	}
	if res.Updated != 1 {
		t.Fatalf("summary = %+v, want updated 1", res)
	}
	if len(st.recs) != 1 {
		t.Fatalf("a record was added or deleted: have %d, want 1", len(st.recs))
	}
	if detailStr(st.find("rec-seed").Details, "state") != "closed" {
		t.Fatal("state not refreshed to closed")
	}
}

func TestSyncLeavesManualRowUntouched(t *testing.T) {
	svc, st, _ := newSyncFixture(t, &fakePRSource{})
	// A manual row the user hand-logged for the same PR.
	st.recs = append(st.recs, &models.Record{
		ID: "rec-manual", RoadmapID: "rm-1", Kind: models.RecordContribution,
		Title: "I logged this myself", Source: models.SourceManual,
		Description: "hand logged",
		Details:     map[string]any{"repo": "octo/repo", "prNumber": 7},
	})
	md := mergedDate()
	svc.prs = &fakePRSource{prs: []github.PRContribution{{
		Repo: "octo/repo", Number: 7, Title: "Fix bug", URL: "https://gh/pr/7",
		State: "merged", CreatedAt: createdDate(), MergedAt: &md,
	}}}

	res, err := svc.SyncYear(context.Background(), "u", 2027)
	if err != nil {
		t.Fatalf("SyncYear: %v", err)
	}
	if res.Added != 1 {
		t.Fatalf("summary = %+v, want added 1 (a new github row)", res)
	}
	if len(st.recs) != 2 {
		t.Fatalf("expected manual + synced = 2 records, got %d", len(st.recs))
	}
	manual := st.find("rec-manual")
	if manual.Title != "I logged this myself" || manual.Description != "hand logged" || manual.Source != models.SourceManual {
		t.Fatalf("manual row was altered: %+v", manual)
	}
}

func TestSyncCooldownRejectsSecondRun(t *testing.T) {
	md := mergedDate()
	src := &fakePRSource{prs: []github.PRContribution{{
		Repo: "octo/repo", Number: 7, Title: "Fix", URL: "u", State: "merged",
		CreatedAt: createdDate(), MergedAt: &md,
	}}}
	svc, _, _ := newSyncFixture(t, src)

	if _, err := svc.SyncYear(context.Background(), "u", 2027); err != nil {
		t.Fatalf("first SyncYear: %v", err)
	}
	if _, err := svc.SyncYear(context.Background(), "u", 2027); !errors.Is(err, ErrCooldown) {
		t.Fatalf("second SyncYear: got %v, want ErrCooldown", err)
	}
}

func TestSyncRequiresConnection(t *testing.T) {
	st := &fakeSyncStore{roadmap: &models.Roadmap{ID: "rm-1", UserID: "u", Year: 2027}}
	conns := NewConnectionService(&fakeConnectionStore{}, nil, testKey(t), nil) // not connected
	svc := NewSyncService(st, conns, &fakePRSource{}, nil)
	if _, err := svc.SyncYear(context.Background(), "u", 2027); !errors.Is(err, ErrNeedsReconnect) {
		t.Fatalf("got %v, want ErrNeedsReconnect", err)
	}
}

func TestSyncUnknownEditionIsNotFound(t *testing.T) {
	svc, _, _ := newSyncFixture(t, &fakePRSource{})
	if _, err := svc.SyncYear(context.Background(), "u", 2099); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestSyncUnauthorizedMarksReconnect(t *testing.T) {
	svc, _, conns := newSyncFixture(t, &fakePRSource{err: github.ErrUnauthorized})
	if _, err := svc.SyncYear(context.Background(), "u", 2027); !errors.Is(err, ErrNeedsReconnect) {
		t.Fatalf("got %v, want ErrNeedsReconnect", err)
	}
	st, _ := conns.Status(context.Background(), "u")
	if !st.NeedsReconnect {
		t.Fatal("connection not marked needs-reconnect after a 401")
	}
}
