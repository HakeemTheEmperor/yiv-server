package service

import (
	"context"
	"errors"
	"math"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// Content states the wrapped reports (decisions/0021). "future" short-circuits a
// year that has not happened; "nothing" means no content scene qualified (the
// frontend shows a warm start-logging card, not the reveal); "quieter" and
// "full" both render the reveal, framed by how much signal the year holds.
const (
	contentFuture  = "future"
	contentNothing = "nothing"
	contentQuieter = "quieter"
	contentFull    = "full"
)

// Scene ids, in reveal order.
const (
	sceneCover    = "cover"
	sceneHeadline = "headline"
	sceneThemes   = "themes"
	scenePlan     = "plan"
	sceneOSS      = "oss"
	sceneBuilt    = "built"
	sceneRhythm   = "rhythm"
	sceneCard     = "card"
)

// maxThemeShares / maxChips cap the lists the themes and built scenes carry, so
// a very broad year does not return an unbounded payload.
const (
	maxThemeShares = 5
	maxChips       = 8
)

// WrappedThresholds are the content-state cutoffs, from config (decisions/0021).
type WrappedThresholds struct {
	FullMinRecords int
	FullMinThemes  int
	MinRecords     int
}

// WrappedStore is the slice of the store WrappedService needs: the read-only
// per-scene aggregates plus the GitHub-connection lookup (the open-source scene
// is hidden unless a connection exists). *store.PostgresStore satisfies it.
type WrappedStore interface {
	CountRecords(ctx context.Context, db store.DBTX, userID string, year int) (int, error)
	ThemeDistribution(ctx context.Context, db store.DBTX, userID string, year int) ([]store.ThemeCount, error)
	PlanStats(ctx context.Context, db store.DBTX, userID string, year int) (store.PlanAgg, error)
	OSSStats(ctx context.Context, db store.DBTX, userID string, year int) (store.OSSAgg, error)
	BuiltStats(ctx context.Context, db store.DBTX, userID string, year int) (store.BuiltAgg, error)
	BuiltChips(ctx context.Context, db store.DBTX, userID string, year int) (themes []*string, stacks []*string, err error)
	MonthHistogram(ctx context.Context, db store.DBTX, userID string, year int) ([12]int, error)
	GetGitHubConnection(ctx context.Context, db store.DBTX, userID string) (*models.GitHubConnection, error)
}

// WrappedService computes the wrapped for one edition on read — no snapshot. It
// resolves the edition state, runs the per-scene aggregates, applies each
// scene's visibility rule and the content-state thresholds, and returns the
// ordered scenes plus meta (decisions/0021; shapes in docs/wrapped-spec.md).
type WrappedService struct {
	store      WrappedStore
	editions   *EditionService
	db         store.DBTX
	thresholds WrappedThresholds
}

// NewWrappedService wires the service to a store, the edition service (for the
// year's lifecycle state), its pool querier, and the content-state thresholds.
func NewWrappedService(st WrappedStore, editions *EditionService, db store.DBTX, th WrappedThresholds) *WrappedService {
	return &WrappedService{store: st, editions: editions, db: db, thresholds: th}
}

// --- result types -----------------------------------------------------------

// Wrapped is the computed payload: the year, its edition state, the content
// state, and the ordered scenes. Scenes is nil for the future / nothing states.
type Wrapped struct {
	Year         int
	EditionState models.EditionState
	ContentState string
	Scenes       []WrappedScene
}

// WrappedScene is one scene tagged with its visibility; the frontend renders the
// visible ones. Data is one of the *Data payloads below (nil for no payload).
type WrappedScene struct {
	ID      string
	Visible bool
	Data    any
}

// Per-scene payloads. Plain domain-shaped structs; the web layer maps them to
// the camelCase wire DTOs.
type (
	CoverData    struct{ Year int; Label string }
	HeadlineData struct{ Moments int }
	ThemeShare   struct {
		Slug string
		Name string
		Pct  int
	}
	ThemesData struct{ Top []ThemeShare }
	PlanData   struct {
		Planned    int
		Done       int
		Completion float64
		Slipped    int
		PulledIn   int
		NetDrift   int
		Dropped    int
	}
	OSSData   struct {
		PRs     int
		Repos   int
		TopRepo string
	}
	BuiltData struct {
		Projects int
		Roles    int
		Chips    []string
	}
	RhythmData struct {
		Months  []int
		Loudest string
		Quarter int
	}
	CardData struct {
		Done     int
		PRs      int
		Projects int
		Moments  int
		TopTheme string
	}
)

// monthNames gives each calendar month its display name for the rhythm scene.
var monthNames = [12]string{
	"January", "February", "March", "April", "May", "June",
	"July", "August", "September", "October", "November", "December",
}

// For computes the wrapped for the user's edition of year. A future year
// short-circuits before any aggregate query. The web layer is expected to have
// already verified that an explicit (non-current) year names an edition the user
// has (a 404 otherwise) — here a current year with no roadmap simply aggregates
// to zero, i.e. the "nothing" state.
func (s *WrappedService) For(ctx context.Context, userID string, year int) (*Wrapped, error) {
	state := s.editions.State(year)

	// A future edition has not happened yet: closed, no scenes.
	if year > s.editions.CurrentYear() {
		return &Wrapped{Year: year, EditionState: state, ContentState: contentFuture}, nil
	}

	records, err := s.store.CountRecords(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	themeCounts, err := s.store.ThemeDistribution(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	plan, err := s.store.PlanStats(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	oss, err := s.store.OSSStats(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	built, err := s.store.BuiltStats(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	themeNames, stacks, err := s.store.BuiltChips(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	months, err := s.store.MonthHistogram(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	hasConn, err := s.hasGitHubConnection(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Derive scene data + visibility.
	th := s.thresholds
	shares := themeShares(themeCounts, records)

	headlineVisible := records >= th.MinRecords
	themesVisible := len(shares) >= 2
	planVisible := plan.Planned > 0
	ossVisible := hasConn && oss.PRs >= 1
	builtVisible := built.Projects >= 1 || built.Roles >= 1
	loudest, busiestQuarter, distinctMonths := rhythmFrom(months)
	rhythmVisible := distinctMonths >= 3

	anyContent := headlineVisible || themesVisible || planVisible || ossVisible || builtVisible || rhythmVisible
	if !anyContent {
		return &Wrapped{Year: year, EditionState: state, ContentState: contentNothing}, nil
	}

	contentState := contentQuieter
	if records >= th.FullMinRecords && len(shares) >= th.FullMinThemes {
		contentState = contentFull
	}

	label := ""
	if state != models.EditionSealed {
		label = "so far"
	}

	completion := 0.0
	if plan.Planned > 0 {
		completion = round2(float64(plan.Done) / float64(plan.Planned))
	}

	topTheme := ""
	if len(shares) > 0 {
		topTheme = shares[0].Name
	}

	scenes := []WrappedScene{
		{ID: sceneCover, Visible: true, Data: CoverData{Year: year, Label: label}},
		{ID: sceneHeadline, Visible: headlineVisible, Data: HeadlineData{Moments: records}},
		{ID: sceneThemes, Visible: themesVisible, Data: ThemesData{Top: shares}},
		{ID: scenePlan, Visible: planVisible, Data: PlanData{
			Planned: plan.Planned, Done: plan.Done, Completion: completion,
			Slipped: plan.Slipped, PulledIn: plan.PulledIn, NetDrift: plan.NetDrift, Dropped: plan.Dropped,
		}},
		{ID: sceneOSS, Visible: ossVisible, Data: OSSData{PRs: oss.PRs, Repos: oss.Repos, TopRepo: oss.TopRepo}},
		{ID: sceneBuilt, Visible: builtVisible, Data: BuiltData{
			Projects: built.Projects, Roles: built.Roles, Chips: chipsFrom(themeNames, stacks),
		}},
		{ID: sceneRhythm, Visible: rhythmVisible, Data: RhythmData{
			Months: months[:], Loudest: loudest, Quarter: busiestQuarter,
		}},
		{ID: sceneCard, Visible: true, Data: CardData{
			Done: plan.Done, PRs: oss.PRs, Projects: built.Projects, Moments: records, TopTheme: topTheme,
		}},
	}

	return &Wrapped{Year: year, EditionState: state, ContentState: contentState, Scenes: scenes}, nil
}

// hasGitHubConnection reports whether the user has a stored connection (the
// open-source scene is hidden without one). A missing row is not an error.
func (s *WrappedService) hasGitHubConnection(ctx context.Context, userID string) (bool, error) {
	_, err := s.store.GetGitHubConnection(ctx, s.db, userID)
	if errors.Is(err, store.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// themeShares turns the raw distribution into the top tagged themes with their
// share of all records (untagged records fold into a hidden "other" that still
// counts toward the denominator, so the shown shares can sum to under 100%).
func themeShares(counts []store.ThemeCount, totalRecords int) []ThemeShare {
	if totalRecords == 0 {
		return nil
	}
	var shares []ThemeShare
	for _, c := range counts {
		if c.ThemeID == nil || c.Slug == nil || c.Name == nil || c.Count == 0 {
			continue // untagged "other", or an empty bucket
		}
		shares = append(shares, ThemeShare{
			Slug: *c.Slug,
			Name: *c.Name,
			Pct:  int(math.Round(float64(c.Count) / float64(totalRecords) * 100)),
		})
		if len(shares) >= maxThemeShares {
			break
		}
	}
	return shares
}

// chipsFrom dedupes the project themes and stacks into one ordered chip list,
// preserving first-seen order and dropping blanks.
func chipsFrom(themeNames, stacks []*string) []string {
	seen := map[string]bool{}
	var chips []string
	add := func(vals []*string) {
		for _, v := range vals {
			if v == nil || *v == "" || seen[*v] {
				continue
			}
			seen[*v] = true
			chips = append(chips, *v)
			if len(chips) >= maxChips {
				return
			}
		}
	}
	add(themeNames)
	add(stacks)
	return chips
}

// rhythmFrom reads the month histogram into the loudest month's name, the
// busiest quarter (1–4), and the count of months that saw any record.
func rhythmFrom(months [12]int) (loudest string, busiestQuarter, distinct int) {
	maxMonth, maxCount := -1, 0
	var quarters [4]int
	for i, c := range months {
		if c > 0 {
			distinct++
			quarters[i/3] += c
		}
		if c > maxCount {
			maxCount, maxMonth = c, i
		}
	}
	if maxMonth >= 0 {
		loudest = monthNames[maxMonth]
	}
	bq, bqCount := 0, -1
	for i, c := range quarters {
		if c > bqCount {
			bqCount, bq = c, i + 1
		}
	}
	busiestQuarter = bq
	return loudest, busiestQuarter, distinct
}

// round2 rounds a ratio to two decimal places (the completion fraction).
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
