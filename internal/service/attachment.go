package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/HakeemTheEmperor/yiv-server/internal/blob"
	"github.com/HakeemTheEmperor/yiv-server/internal/media"
	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// AttachmentStore is the slice of the store AttachmentService needs.
type AttachmentStore interface {
	GetRecord(ctx context.Context, db store.DBTX, userID, id string) (*models.Record, error)
	InsertAttachment(ctx context.Context, db store.DBTX, a *models.Attachment) (*models.Attachment, error)
	ListAttachments(ctx context.Context, db store.DBTX, recordID string) ([]models.Attachment, error)
	GetAttachment(ctx context.Context, db store.DBTX, userID, id string) (*models.Attachment, error)
	DeleteAttachment(ctx context.Context, db store.DBTX, userID, id string) error
	ReorderAttachments(ctx context.Context, db store.DBTX, recordID string, orderedIDs []string) error
}

// AttachmentService runs the image pipeline (decisions/0011): it owns the
// upload validation (type, size, per-record count), metadata stripping, and the
// blob + row writes, plus listing and deletion (blob and row together).
type AttachmentService struct {
	store AttachmentStore
	blobs blob.Store
	db    store.DBTX
}

// NewAttachmentService wires the service to a store, a blob backend, and the
// pool querier.
func NewAttachmentService(st AttachmentStore, blobs blob.Store, db store.DBTX) *AttachmentService {
	return &AttachmentService{store: st, blobs: blobs, db: db}
}

// Upload validates and sanitises an image, stores the blob, and writes the
// attachment row for a record the user owns. The raw bytes come decoded from
// the multipart handler (p-403); this is the one code path for dev and prod.
func (s *AttachmentService) Upload(ctx context.Context, userID, recordID string, data []byte) (*models.Attachment, error) {
	rec, err := s.store.GetRecord(ctx, s.db, userID, recordID)
	if err != nil {
		return nil, mapNotFound(err) // ownership + existence
	}
	if len(rec.Attachments) >= media.MaxPerRecord {
		return nil, validationf("a record can have at most %d images", media.MaxPerRecord)
	}

	img, err := media.Process(data)
	if err != nil {
		switch {
		case errors.Is(err, media.ErrTooLarge):
			return nil, validationf("image exceeds the %d MB limit", media.MaxBytes>>20)
		case errors.Is(err, media.ErrUnsupported):
			return nil, validationf("unsupported image type — JPEG, PNG, and WebP only")
		default:
			return nil, err
		}
	}

	key, err := objectKey(recordID, img.Ext())
	if err != nil {
		return nil, err
	}
	if err := s.blobs.Put(ctx, key, img.ContentType, img.Data); err != nil {
		return nil, err
	}

	created, err := s.store.InsertAttachment(ctx, s.db, &models.Attachment{
		RecordID:    recordID,
		StorageKey:  key,
		ContentType: img.ContentType,
		ByteSize:    len(img.Data),
		Width:       &img.Width,
		Height:      &img.Height,
	})
	if err != nil {
		// Roll back the orphaned blob on a failed row write (best effort).
		_ = s.blobs.Delete(ctx, key)
		return nil, err
	}
	return created, nil
}

// List returns a record's attachments, after an ownership check.
func (s *AttachmentService) List(ctx context.Context, userID, recordID string) ([]models.Attachment, error) {
	if _, err := s.store.GetRecord(ctx, s.db, userID, recordID); err != nil {
		return nil, mapNotFound(err)
	}
	return s.store.ListAttachments(ctx, s.db, recordID)
}

// Get loads one attachment the user owns (for serving its bytes/URL in p-403).
func (s *AttachmentService) Get(ctx context.Context, userID, id string) (*models.Attachment, error) {
	a, err := s.store.GetAttachment(ctx, s.db, userID, id)
	if err != nil {
		return nil, mapNotFound(err)
	}
	return a, nil
}

// Delete removes an attachment the user owns — the row first, then its blob
// (best effort, so a storage hiccup never leaves a dangling row).
func (s *AttachmentService) Delete(ctx context.Context, userID, id string) error {
	a, err := s.store.GetAttachment(ctx, s.db, userID, id)
	if err != nil {
		return mapNotFound(err)
	}
	if err := s.store.DeleteAttachment(ctx, s.db, userID, id); err != nil {
		return mapNotFound(err)
	}
	_ = s.blobs.Delete(ctx, a.StorageKey)
	return nil
}

// Reorder renumbers a record's attachments to match orderedIDs (sort order),
// returning them in the new order. The ids must be exactly the record's current
// attachments — no adds or drops. Like Upload and Delete, it is not gated by the
// edition seal (images are not the plan, decisions/0013/0015); it only requires
// the record be owned by the user.
func (s *AttachmentService) Reorder(ctx context.Context, userID, recordID string, orderedIDs []string) ([]models.Attachment, error) {
	rec, err := s.store.GetRecord(ctx, s.db, userID, recordID)
	if err != nil {
		return nil, mapNotFound(err) // ownership + existence
	}
	if err := sameAttachmentSet(rec.Attachments, orderedIDs); err != nil {
		return nil, err
	}
	if err := s.store.ReorderAttachments(ctx, s.db, recordID, orderedIDs); err != nil {
		return nil, err
	}
	return s.store.ListAttachments(ctx, s.db, recordID)
}

// Blobs exposes the blob backend so the serve handler (p-403) can stream a
// local object or redirect to an s3 URL.
func (s *AttachmentService) Blobs() blob.Store { return s.blobs }

// sameAttachmentSet checks orderedIDs is a permutation of the record's
// attachment ids — no adds, drops, or duplicates.
func sameAttachmentSet(current []models.Attachment, orderedIDs []string) error {
	if len(current) != len(orderedIDs) {
		return validationf("orderedIds must list all %d images of the record (got %d)", len(current), len(orderedIDs))
	}
	want := make(map[string]bool, len(current))
	for _, a := range current {
		want[a.ID] = true
	}
	seen := make(map[string]bool, len(orderedIDs))
	for _, id := range orderedIDs {
		if !want[id] {
			return validationf("orderedIds contains %s, which is not an image of this record", id)
		}
		if seen[id] {
			return validationf("orderedIds contains a duplicate: %s", id)
		}
		seen[id] = true
	}
	return nil
}

// objectKey builds a collision-resistant storage key under a record's prefix.
func objectKey(recordID, ext string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "records/" + recordID + "/" + hex.EncodeToString(b[:]) + ext, nil
}
