package service

import (
	"context"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// UserStore is the slice of the store UserService needs.
type UserStore interface {
	GetUser(ctx context.Context, db store.DBTX, id string) (*models.User, error)
}

// UserService reads the authenticated user (for /api/me and the auth
// middleware).
type UserService struct {
	store UserStore
	db    store.DBTX
}

// NewUserService wires the service to a store and its pool querier.
func NewUserService(st UserStore, db store.DBTX) *UserService {
	return &UserService{store: st, db: db}
}

// Get loads a user by id, mapping a missing row to ErrNotFound.
func (s *UserService) Get(ctx context.Context, id string) (*models.User, error) {
	u, err := s.store.GetUser(ctx, s.db, id)
	if err != nil {
		return nil, mapNotFound(err)
	}
	return u, nil
}
