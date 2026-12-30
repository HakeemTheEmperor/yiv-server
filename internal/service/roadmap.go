package service

import (
	"context"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// RoadmapStore is the slice of the store RoadmapService needs.
type RoadmapStore interface {
	GetOrCreateRoadmap(ctx context.Context, db store.DBTX, userID string, year int) (*models.Roadmap, error)
	ListItemsByQuarter(ctx context.Context, db store.DBTX, roadmapID string, quarter int) ([]models.Item, error)
	ListThemes(ctx context.Context, db store.DBTX) ([]models.Theme, error)
}

// RoadmapService reads the roadmap view and the theme vocabulary.
type RoadmapService struct {
	store RoadmapStore
	db    store.DBTX
}

// NewRoadmapService wires the service to a store and its pool querier.
func NewRoadmapService(st RoadmapStore, db store.DBTX) *RoadmapService {
	return &RoadmapService{store: st, db: db}
}

// RoadmapView is a year's roadmap with its items grouped by quarter (index 0 =
// Q1 … index 3 = Q4), each quarter in manual sort order.
type RoadmapView struct {
	Roadmap  *models.Roadmap
	Quarters [4][]models.Item
}

// View returns the user's roadmap for year (creating it if absent) with every
// quarter's items loaded.
func (s *RoadmapService) View(ctx context.Context, userID string, year int) (*RoadmapView, error) {
	rm, err := s.store.GetOrCreateRoadmap(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	view := &RoadmapView{Roadmap: rm}
	for q := 1; q <= 4; q++ {
		items, err := s.store.ListItemsByQuarter(ctx, s.db, rm.ID, q)
		if err != nil {
			return nil, err
		}
		view.Quarters[q-1] = items
	}
	return view, nil
}

// Themes returns the active theme vocabulary, in sort order.
func (s *RoadmapService) Themes(ctx context.Context) ([]models.Theme, error) {
	return s.store.ListThemes(ctx, s.db)
}
