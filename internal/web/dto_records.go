package web

import (
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
)

// --- v1 DTOs (camelCase wire shapes, per docs/api-contract.md) --------------

type attachmentDTO struct {
	ID          string `json:"id"`
	RecordID    string `json:"recordId"`
	URL         string `json:"url"`
	ContentType string `json:"contentType"`
	ByteSize    int    `json:"byteSize"`
	Width       *int   `json:"width"`
	Height      *int   `json:"height"`
	SortOrder   int    `json:"sortOrder"`
}

type recordDTO struct {
	ID            string          `json:"id"`
	Kind          string          `json:"kind"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	Theme         *themeLiteDTO   `json:"theme"`
	URL           *string         `json:"url"`
	OccurredOn    string          `json:"occurredOn"`
	EndedOn       *string         `json:"endedOn"`
	Source        string          `json:"source"`
	RoadmapItemID *string         `json:"roadmapItemId"`
	Details       map[string]any  `json:"details"`
	Attachments   []attachmentDTO `json:"attachments"`
	CreatedAt     string          `json:"createdAt"`
	UpdatedAt     string          `json:"updatedAt"`
}

type editionDTO struct {
	Year    int    `json:"year"`
	State   string `json:"state"`
	Current bool   `json:"current"`
}

// --- v1 mappers -------------------------------------------------------------

// attachmentURL is the app-facing URL for an attachment (served or redirected
// by GET /api/attachments/{id}).
func attachmentURL(id string) string { return "/api/attachments/" + id }

func toAttachmentDTO(a models.Attachment) attachmentDTO {
	return attachmentDTO{
		ID:          a.ID,
		RecordID:    a.RecordID,
		URL:         attachmentURL(a.ID),
		ContentType: a.ContentType,
		ByteSize:    a.ByteSize,
		Width:       a.Width,
		Height:      a.Height,
		SortOrder:   a.SortOrder,
	}
}

func toRecordDTO(re models.Record) recordDTO {
	var theme *themeLiteDTO
	if re.Theme != nil {
		theme = &themeLiteDTO{ID: re.Theme.ID, Slug: re.Theme.Slug, Name: re.Theme.Name}
	}
	details := re.Details
	if details == nil {
		details = map[string]any{} // the contract shows {} not null
	}
	atts := make([]attachmentDTO, 0, len(re.Attachments))
	for _, a := range re.Attachments {
		atts = append(atts, toAttachmentDTO(a))
	}
	return recordDTO{
		ID:            re.ID,
		Kind:          string(re.Kind),
		Title:         re.Title,
		Description:   re.Description,
		Theme:         theme,
		URL:           re.URL,
		OccurredOn:    re.OccurredOn.Format(dateLayout),
		EndedOn:       formatDatePtr(re.EndedOn),
		Source:        string(re.Source),
		RoadmapItemID: re.RoadmapItemID,
		Details:       details,
		Attachments:   atts,
		CreatedAt:     re.CreatedAt.Format(time.RFC3339),
		UpdatedAt:     re.UpdatedAt.Format(time.RFC3339),
	}
}

func toEditionDTO(e models.Edition, currentYear int) editionDTO {
	return editionDTO{Year: e.Year, State: string(e.State), Current: e.Year == currentYear}
}
