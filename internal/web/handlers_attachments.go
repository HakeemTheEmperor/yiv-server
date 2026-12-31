package web

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/HakeemTheEmperor/yiv-server/internal/blob"
	"github.com/HakeemTheEmperor/yiv-server/internal/media"
)

// maxUploadBytes bounds a multipart upload: the image cap plus slack for the
// multipart envelope. media.Process enforces the exact 10 MB image limit.
const maxUploadBytes = media.MaxBytes + (1 << 20)

// handleUploadAttachment accepts a multipart image for a record, runs it
// through the pipeline (validate, strip EXIF, capture dimensions, store), and
// returns the created Attachment.
func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeErrorCode(w, http.StatusBadRequest, "validation", "upload too large or not valid multipart form data")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, "validation", "a multipart \"file\" field is required")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, "validation", "could not read the uploaded file")
		return
	}

	att, err := s.attachments.Upload(r.Context(), userID(r.Context()), r.PathValue("id"), data)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusCreated, toAttachmentDTO(*att))
}

type reorderAttachmentsReq struct {
	OrderedIDs []string `json:"orderedIds"`
}

// handleReorderAttachments renumbers a record's images to match orderedIds and
// returns the record's attachments in their new order.
func (s *Server) handleReorderAttachments(w http.ResponseWriter, r *http.Request) {
	var req reorderAttachmentsReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	atts, err := s.attachments.Reorder(r.Context(), userID(r.Context()), r.PathValue("id"), req.OrderedIDs)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]attachmentDTO, len(atts))
	for i, a := range atts {
		out[i] = toAttachmentDTO(a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"attachments": out})
}

// handleServeAttachment serves an attachment's bytes (dev/local) or redirects
// to a presigned/public URL (prod/s3).
func (s *Server) handleServeAttachment(w http.ResponseWriter, r *http.Request) {
	att, err := s.attachments.Get(r.Context(), userID(r.Context()), r.PathValue("id"))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	blobs := s.attachments.Blobs()
	if url, err := blobs.URL(r.Context(), att.StorageKey); err != nil {
		writeError(w, s.logger, err)
		return
	} else if url != "" {
		http.Redirect(w, r, url, http.StatusFound)
		return
	}

	rc, err := blobs.Open(r.Context(), att.StorageKey)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			writeErrorCode(w, http.StatusNotFound, "not_found", "resource not found")
			return
		}
		writeError(w, s.logger, err)
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Type", att.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(att.ByteSize))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

// handleDeleteAttachment removes an attachment (row + blob).
func (s *Server) handleDeleteAttachment(w http.ResponseWriter, r *http.Request) {
	if err := s.attachments.Delete(r.Context(), userID(r.Context()), r.PathValue("id")); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
