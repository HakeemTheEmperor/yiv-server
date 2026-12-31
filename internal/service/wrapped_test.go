package service

import (
	"context"
	"testing"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// fakeWrappedStore returns canned aggregates, so the service's visibility and
// content-state logic can be exercised without a database. hasConn toggles the
// GitHub-connection lookup.
type fakeWrappedStore struct {
	records   int
	themes    []store.ThemeCount
	plan      store.PlanAgg
	oss       store.OSSAgg
	built     store.BuiltAgg
	chipNames []*string
	chipStack []*string
	months    [12]int
	hasConn   bool
}

func (f *fakeWrappedStore) CountRecords(_ context.Context, _ store.DBTX, _ string, _ int) (int, error) {
	return f.records, nil
}
func (f *fakeWrappedStore) ThemeDistribution(_ context.Context, _ store.DBTX, _ string, _ int) ([]store.ThemeCount, error) {
	return f.themes, nil
}
func (f *fakeWrappedStore) PlanStats(_ context.Context, _ store.DBTX, _ string, _ int) (store.PlanAgg, error) {
	return f.plan, nil
}
func (f *fakeWrappedStore) OSSStats(_ context.Context, _ store.DBTX, _ string, _ int) (store.OSSAgg, error) {
	return f.oss, nil
}
func (f *fakeWrappedStore) BuiltStats(_ context.Context, _ store.DBTX, _ string, _ int) (store.BuiltAgg, error) {
	return f.built, nil
}
func (f *fakeWrappedStore) BuiltChips(_ context.Context, _ store.DBTX, _ string, _ int) ([]*string, []*string, error) {
	return f.chipNames, f.chipStack, nil
}
func (f *fakeWrappedStore) MonthHistogram(_ context.Context, _ store.DBTX, _ string, _ int) ([12]int, error) {
	return f.months, nil
}
func (f *fakeWrappedStore) GetGitHubConnection(_ context.Context, _ store.DBTX, _ string) (*models.GitHubConnection, error) {
	if f.hasConn {
		return &models.GitHubConnection{}, nil
	}
	return nil, store.ErrNoRows
}

// defaultThresholds mirrors the config defaults (decisions/0021).
func defaultThresholds() WrappedThresholds {
	return WrappedThresholds{FullMinRecords: 12, FullMinThemes: 2, MinRecords: 3}
}

// wrappedServiceWith builds a WrappedService over the fake store, with the clock
// pinned to June 2026 (so 2026 is live, 2027 future, a past year sealed by June).
func wrappedServiceWith(f *fakeWrappedStore) *WrappedService {
	eds := NewEditionService(&fakeEditionStore{}, nil)
	eds.now = at(2026, time.June, 1)
	return NewWrappedService(f, eds, nil, defaultThresholds())
}

// scene returns the named scene from a computed wrapped, failing if absent.
func scene(t *testing.T, wr *Wrapped, id string) WrappedScene {
	t.Helper()
	for _, sc := range wr.Scenes {
		if sc.ID == id {
			return sc
		}
	}
	t.Fatalf("scene %q not found", id)
	return WrappedScene{}
}

func strptr(s string) *string { return &s }
func iptr(n int) *int          { return &n }

// TestWrappedFutureShortCircuits confirms a future edition reports no scenes.
func TestWrappedFutureShortCircuits(t *testing.T) {
	f := &fakeWrappedStore{records: 100} // would otherwise be a full wrapped
	svc := wrappedServiceWith(f)

	wr, err := svc.For(context.Background(), "u1", 2027)
	if err != nil {
		t.Fatalf("For: %v", err)
	}
	if wr.ContentState != contentFuture {
		t.Errorf("contentState = %q, want %q", wr.ContentState, contentFuture)
	}
	if wr.Scenes != nil {
		t.Errorf("future wrapped should carry no scenes, got %d", len(wr.Scenes))
	}
}

// TestWrappedNothingWhenEmpty confirms an empty year reports the nothing state
// with no scenes (the frontend shows a start-logging card, not the reveal).
func TestWrappedNothingWhenEmpty(t *testing.T) {
	svc := wrappedServiceWith(&fakeWrappedStore{})

	wr, err := svc.For(context.Background(), "u1", 2026)
	if err != nil {
		t.Fatalf("For: %v", err)
	}
	if wr.ContentState != contentNothing {
		t.Errorf("contentState = %q, want %q", wr.ContentState, contentNothing)
	}
	if wr.Scenes != nil {
		t.Errorf("nothing wrapped should carry no scenes, got %d", len(wr.Scenes))
	}
}

// TestWrappedContentStateThresholds walks the quieter/full boundary: ≥12 records
// across ≥2 themes is full; below either bar is quieter.
func TestWrappedContentStateThresholds(t *testing.T) {
	twoThemes := []store.ThemeCount{
		{ThemeID: iptr(1), Slug: strptr("open-source"), Name: strptr("Open source"), Count: 8},
		{ThemeID: iptr(2), Slug: strptr("craft"), Name: strptr("Craft"), Count: 4},
	}
	oneTheme := []store.ThemeCount{
		{ThemeID: iptr(1), Slug: strptr("open-source"), Name: strptr("Open source"), Count: 12},
	}

	cases := []struct {
		name    string
		records int
		themes  []store.ThemeCount
		want    string
	}{
		{"12 records, 2 themes is full", 12, twoThemes, contentFull},
		{"11 records, 2 themes is quieter", 11, twoThemes, contentQuieter},
		{"12 records, 1 theme is quieter", 12, oneTheme, contentQuieter},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := wrappedServiceWith(&fakeWrappedStore{records: tc.records, themes: tc.themes})
			wr, err := svc.For(context.Background(), "u1", 2026)
			if err != nil {
				t.Fatalf("For: %v", err)
			}
			if wr.ContentState != tc.want {
				t.Errorf("contentState = %q, want %q", wr.ContentState, tc.want)
			}
		})
	}
}

// TestWrappedSceneVisibility checks each scene's own data rule.
func TestWrappedSceneVisibility(t *testing.T) {
	// A year with a merged PR but no GitHub connection: the OSS scene hides.
	t.Run("oss hidden without a connection", func(t *testing.T) {
		f := &fakeWrappedStore{records: 4, oss: store.OSSAgg{PRs: 5, Repos: 2, TopRepo: "a/b"}, hasConn: false}
		wr := mustWrapped(t, f)
		if scene(t, wr, sceneOSS).Visible {
			t.Error("oss scene should be hidden without a connection")
		}
	})
	t.Run("oss hidden with a connection but no merged PR", func(t *testing.T) {
		f := &fakeWrappedStore{records: 4, oss: store.OSSAgg{PRs: 0}, hasConn: true}
		wr := mustWrapped(t, f)
		if scene(t, wr, sceneOSS).Visible {
			t.Error("oss scene should be hidden with no merged PR")
		}
	})
	t.Run("oss shown with a connection and a merged PR", func(t *testing.T) {
		f := &fakeWrappedStore{records: 4, oss: store.OSSAgg{PRs: 3, Repos: 2, TopRepo: "a/b"}, hasConn: true}
		wr := mustWrapped(t, f)
		if !scene(t, wr, sceneOSS).Visible {
			t.Error("oss scene should be shown")
		}
	})
	t.Run("plan hidden with no items", func(t *testing.T) {
		f := &fakeWrappedStore{records: 4, plan: store.PlanAgg{Planned: 0}}
		wr := mustWrapped(t, f)
		if scene(t, wr, scenePlan).Visible {
			t.Error("plan scene should be hidden with no items")
		}
	})
	t.Run("rhythm hidden under three months", func(t *testing.T) {
		f := &fakeWrappedStore{records: 4}
		f.months[0], f.months[1] = 2, 2 // only two distinct months
		wr := mustWrapped(t, f)
		if scene(t, wr, sceneRhythm).Visible {
			t.Error("rhythm scene should be hidden under three months")
		}
	})
	t.Run("rhythm shown at three months, with loudest + busiest quarter", func(t *testing.T) {
		f := &fakeWrappedStore{records: 7}
		f.months[0], f.months[1], f.months[4] = 1, 5, 1 // Jan, Feb(loudest), May → Q1 busiest
		wr := mustWrapped(t, f)
		sc := scene(t, wr, sceneRhythm)
		if !sc.Visible {
			t.Fatal("rhythm scene should be shown at three months")
		}
		d := sc.Data.(RhythmData)
		if d.Loudest != "February" {
			t.Errorf("loudest = %q, want February", d.Loudest)
		}
		if d.Quarter != 1 {
			t.Errorf("busiest quarter = %d, want 1", d.Quarter)
		}
	})
}

// TestWrappedThemeShares confirms the distribution becomes top shares by % of all
// records, with the untagged "other" bucket dropped from the visible list but
// still counted in the denominator.
func TestWrappedThemeShares(t *testing.T) {
	f := &fakeWrappedStore{
		records: 10,
		themes: []store.ThemeCount{
			{ThemeID: iptr(1), Slug: strptr("open-source"), Name: strptr("Open source"), Count: 5},
			{ThemeID: iptr(2), Slug: strptr("craft"), Name: strptr("Craft"), Count: 3},
			{ThemeID: nil, Slug: nil, Name: nil, Count: 2}, // untagged "other"
		},
	}
	wr := mustWrapped(t, f)
	sc := scene(t, wr, sceneThemes)
	if !sc.Visible {
		t.Fatal("themes scene should be visible with two tagged themes")
	}
	d := sc.Data.(ThemesData)
	if len(d.Top) != 2 {
		t.Fatalf("top themes = %d, want 2 (other dropped)", len(d.Top))
	}
	if d.Top[0].Slug != "open-source" || d.Top[0].Pct != 50 {
		t.Errorf("top[0] = %+v, want open-source 50%%", d.Top[0])
	}
	if d.Top[1].Pct != 30 {
		t.Errorf("top[1] pct = %d, want 30 (of all 10 records)", d.Top[1].Pct)
	}
	// The card scene's topTheme is the leading theme.
	if got := scene(t, wr, sceneCard).Data.(CardData).TopTheme; got != "Open source" {
		t.Errorf("card topTheme = %q, want Open source", got)
	}
}

// TestWrappedPlanCompletion checks the completion fraction and that cover/card
// are always present when a wrapped shows.
func TestWrappedPlanCompletion(t *testing.T) {
	f := &fakeWrappedStore{records: 4, plan: store.PlanAgg{Planned: 8, Done: 6, Slipped: 2, NetDrift: 3}}
	wr := mustWrapped(t, f)
	d := scene(t, wr, scenePlan).Data.(PlanData)
	if d.Completion != 0.75 {
		t.Errorf("completion = %v, want 0.75", d.Completion)
	}
	if !scene(t, wr, sceneCover).Visible || !scene(t, wr, sceneCard).Visible {
		t.Error("cover and card should always be visible when a wrapped shows")
	}
}

// TestWrappedCoverLabel confirms the "so far" label on a live edition and its
// absence once the edition seals.
func TestWrappedCoverLabel(t *testing.T) {
	// 2026 is live at the pinned clock → "so far".
	live := mustWrapped(t, &fakeWrappedStore{records: 4})
	if scene(t, live, sceneCover).Data.(CoverData).Label != "so far" {
		t.Error("a live edition's cover should be labelled \"so far\"")
	}

	// 2024 past the grace boundary by June 2026 → sealed → no label.
	svc := wrappedServiceWith(&fakeWrappedStore{records: 4})
	sealed, err := svc.For(context.Background(), "u1", 2024)
	if err != nil {
		t.Fatalf("For: %v", err)
	}
	if sealed.EditionState != models.EditionSealed {
		t.Fatalf("2024 edition state = %q, want sealed", sealed.EditionState)
	}
	if scene(t, sealed, sceneCover).Data.(CoverData).Label != "" {
		t.Error("a sealed edition's cover should carry no label")
	}
}

// TestWrappedChips confirms project themes and stacks dedupe into one chip list.
func TestWrappedChips(t *testing.T) {
	f := &fakeWrappedStore{
		records:   4,
		built:     store.BuiltAgg{Projects: 2},
		chipNames: []*string{strptr("Open source"), strptr("Open source"), nil},
		chipStack: []*string{strptr("Go"), nil, strptr("TypeScript")},
	}
	wr := mustWrapped(t, f)
	sc := scene(t, wr, sceneBuilt)
	if !sc.Visible {
		t.Fatal("built scene should be visible with a project")
	}
	chips := sc.Data.(BuiltData).Chips
	want := []string{"Open source", "Go", "TypeScript"}
	if len(chips) != len(want) {
		t.Fatalf("chips = %v, want %v", chips, want)
	}
	for i := range want {
		if chips[i] != want[i] {
			t.Fatalf("chips = %v, want %v", chips, want)
		}
	}
}

// mustWrapped computes the 2026 wrapped or fails the test.
func mustWrapped(t *testing.T, f *fakeWrappedStore) *Wrapped {
	t.Helper()
	wr, err := wrappedServiceWith(f).For(context.Background(), "u1", 2026)
	if err != nil {
		t.Fatalf("For: %v", err)
	}
	return wr
}
