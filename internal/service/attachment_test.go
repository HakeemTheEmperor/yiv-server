package service

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"strconv"
	"testing"

	"github.com/HakeemTheEmperor/yiv-server/internal/blob"
	"github.com/HakeemTheEmperor/yiv-server/internal/media"
	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// fakeAttachmentStore holds one record and its attachments in memory.
type fakeAttachmentStore struct {
	rec  *models.Record
	atts []models.Attachment
	seq  int
}

func (f *fakeAttachmentStore) GetRecord(_ context.Context, _ store.DBTX, _, id string) (*models.Record, error) {
	if f.rec == nil || f.rec.ID != id {
		return nil, store.ErrNoRows
	}
	cp := *f.rec
	cp.Attachments = append([]models.Attachment(nil), f.atts...)
	return &cp, nil
}

func (f *fakeAttachmentStore) InsertAttachment(_ context.Context, _ store.DBTX, a *models.Attachment) (*models.Attachment, error) {
	f.seq++
	cp := *a
	cp.ID = "att-" + strconv.Itoa(f.seq)
	cp.SortOrder = len(f.atts)
	f.atts = append(f.atts, cp)
	return &cp, nil
}

func (f *fakeAttachmentStore) ListAttachments(_ context.Context, _ store.DBTX, _ string) ([]models.Attachment, error) {
	return f.atts, nil
}

func (f *fakeAttachmentStore) GetAttachment(_ context.Context, _ store.DBTX, _, id string) (*models.Attachment, error) {
	for _, a := range f.atts {
		if a.ID == id {
			cp := a
			return &cp, nil
		}
	}
	return nil, store.ErrNoRows
}

func (f *fakeAttachmentStore) DeleteAttachment(_ context.Context, _ store.DBTX, _, id string) error {
	for i, a := range f.atts {
		if a.ID == id {
			f.atts = append(f.atts[:i], f.atts[i+1:]...)
			return nil
		}
	}
	return store.ErrNoRows
}

func (f *fakeAttachmentStore) ReorderAttachments(_ context.Context, _ store.DBTX, _ string, orderedIDs []string) error {
	byID := make(map[string]models.Attachment, len(f.atts))
	for _, a := range f.atts {
		byID[a.ID] = a
	}
	next := make([]models.Attachment, 0, len(orderedIDs))
	for i, id := range orderedIDs {
		a := byID[id]
		a.SortOrder = i
		next = append(next, a)
	}
	f.atts = next
	return nil
}

func jpegWithExif(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	base := buf.Bytes()
	payload := append([]byte("Exif\x00\x00"), []byte("II*\x00GPS-fake-coordinates")...)
	segLen := len(payload) + 2
	app1 := append([]byte{0xFF, 0xE1, byte(segLen >> 8), byte(segLen & 0xFF)}, payload...)
	out := make([]byte, 0, len(base)+len(app1))
	out = append(out, base[:2]...)
	out = append(out, app1...)
	out = append(out, base[2:]...)
	return out
}

func newAttachmentSvc(t *testing.T) (*AttachmentService, *fakeAttachmentStore, blob.Store) {
	t.Helper()
	local, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	fake := &fakeAttachmentStore{rec: &models.Record{ID: "rec-1", RoadmapID: "rm-1"}}
	return NewAttachmentService(fake, local, nil), fake, local
}

// TestUploadStripsExifAndRecordsDimensions is the dev (local) round trip: a
// JPEG with GPS EXIF is stored with its metadata stripped and its dimensions
// recorded on the row.
func TestUploadStripsExifAndRecordsDimensions(t *testing.T) {
	svc, _, local := newAttachmentSvc(t)
	ctx := context.Background()

	att, err := svc.Upload(ctx, "user-1", "rec-1", jpegWithExif(t, 200, 150))
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if att.ContentType != "image/jpeg" {
		t.Errorf("contentType = %q, want image/jpeg", att.ContentType)
	}
	if att.Width == nil || *att.Width != 200 || att.Height == nil || *att.Height != 150 {
		t.Errorf("dimensions = %v x %v, want 200x150", att.Width, att.Height)
	}
	if att.ByteSize <= 0 {
		t.Errorf("byteSize = %d, want > 0", att.ByteSize)
	}

	// The stored blob must not carry the EXIF/GPS bytes.
	rc, err := local.Open(ctx, att.StorageKey)
	if err != nil {
		t.Fatalf("Open stored blob: %v", err)
	}
	defer rc.Close()
	stored, _ := io.ReadAll(rc)
	if bytes.Contains(stored, []byte("Exif\x00\x00")) || bytes.Contains(stored, []byte("GPS-fake")) {
		t.Error("stored blob still contains EXIF/GPS data")
	}
}

func TestUploadRejectsBadType(t *testing.T) {
	svc, _, _ := newAttachmentSvc(t)
	_, err := svc.Upload(context.Background(), "user-1", "rec-1", []byte("not an image at all"))
	if !errors.Is(err, ErrValidation) {
		t.Errorf("error = %v, want ErrValidation", err)
	}
}

func TestUploadRejectsThirteenth(t *testing.T) {
	svc, fake, _ := newAttachmentSvc(t)
	// Pre-fill the record with the maximum number of attachments.
	for i := 0; i < media.MaxPerRecord; i++ {
		fake.atts = append(fake.atts, models.Attachment{ID: "att-pre-" + strconv.Itoa(i), RecordID: "rec-1"})
	}
	_, err := svc.Upload(context.Background(), "user-1", "rec-1", jpegWithExif(t, 50, 50))
	if !errors.Is(err, ErrValidation) {
		t.Errorf("13th upload: error = %v, want ErrValidation", err)
	}
}

func TestUploadRejectsUnknownRecord(t *testing.T) {
	svc, _, _ := newAttachmentSvc(t)
	_, err := svc.Upload(context.Background(), "user-1", "missing", jpegWithExif(t, 50, 50))
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

// TestReorderAttachments renumbers three images and rejects a set that is not a
// permutation of the record's attachments.
func TestReorderAttachments(t *testing.T) {
	svc, _, _ := newAttachmentSvc(t)
	ctx := context.Background()
	a1, _ := svc.Upload(ctx, "user-1", "rec-1", jpegWithExif(t, 10, 10))
	a2, _ := svc.Upload(ctx, "user-1", "rec-1", jpegWithExif(t, 10, 10))
	a3, _ := svc.Upload(ctx, "user-1", "rec-1", jpegWithExif(t, 10, 10))

	want := []string{a3.ID, a1.ID, a2.ID}
	got, err := svc.Reorder(ctx, "user-1", "rec-1", want)
	if err != nil {
		t.Fatalf("Reorder: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d attachments, want 3", len(got))
	}
	for i, a := range got {
		if a.ID != want[i] {
			t.Errorf("position %d = %s, want %s", i, a.ID, want[i])
		}
		if a.SortOrder != i {
			t.Errorf("%s sortOrder = %d, want %d", a.ID, a.SortOrder, i)
		}
	}

	// A set that drops an image is rejected.
	if _, err := svc.Reorder(ctx, "user-1", "rec-1", []string{a1.ID, a2.ID}); !errors.Is(err, ErrValidation) {
		t.Errorf("short set: error = %v, want ErrValidation", err)
	}
	// A duplicate is rejected.
	if _, err := svc.Reorder(ctx, "user-1", "rec-1", []string{a1.ID, a1.ID, a2.ID}); !errors.Is(err, ErrValidation) {
		t.Errorf("duplicate: error = %v, want ErrValidation", err)
	}
	// An unknown record is a not-found.
	if _, err := svc.Reorder(ctx, "user-1", "missing", []string{a1.ID}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown record: error = %v, want ErrNotFound", err)
	}
}
