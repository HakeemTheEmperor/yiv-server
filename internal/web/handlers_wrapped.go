package web

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/HakeemTheEmperor/yiv-server/internal/service"
)

// The wrapped (v2, decisions/0021): a read-only aggregation of one edition's
// records + roadmap into the ordered scenes the frontend reveal renders. The
// endpoint holds no threshold logic beyond parsing ?year=; the service decides
// visibility and content state. Shapes in docs/wrapped-spec.md.

// handleWrapped returns the wrapped for ?year= (default the current edition). An
// explicit year naming an edition the user never created is a 404 (like the
// roadmap/records reads, decisions/0013).
func (s *Server) handleWrapped(w http.ResponseWriter, r *http.Request) {
	year := currentYear()
	if v := r.URL.Query().Get("year"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 2000 || n > 3000 {
			writeErrorCode(w, http.StatusBadRequest, "validation", "year must be a 4-digit year")
			return
		}
		if n != currentYear() {
			if err := s.editions.MustExist(r.Context(), userID(r.Context()), n); err != nil {
				writeError(w, s.logger, err)
				return
			}
		}
		year = n
	}

	wr, err := s.wrapped.For(r.Context(), userID(r.Context()), year)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toWrappedDTO(wr))
}

// --- DTO --------------------------------------------------------------------

type wrappedDTO struct {
	Year         int               `json:"year"`
	EditionState string            `json:"editionState"`
	ContentState string            `json:"contentState"`
	Scenes       []wrappedSceneDTO `json:"scenes,omitempty"`
	Message      string            `json:"message,omitempty"`
}

type wrappedSceneDTO struct {
	ID      string `json:"id"`
	Visible bool   `json:"visible"`
	Data    any    `json:"data"`
}

// toWrappedDTO maps the computed wrapped to the wire shape. The future / nothing
// states carry a message and no scenes; the others carry the ordered scenes with
// each scene's data mapped to its camelCase payload.
func toWrappedDTO(wr *service.Wrapped) wrappedDTO {
	out := wrappedDTO{
		Year:         wr.Year,
		EditionState: string(wr.EditionState),
		ContentState: wr.ContentState,
	}
	switch wr.ContentState {
	case "future":
		out.Message = fmt.Sprintf("%d hasn't happened yet.", wr.Year)
		return out
	case "nothing":
		out.Message = fmt.Sprintf("Nothing logged for %d yet — start recording your work.", wr.Year)
		return out
	}
	out.Scenes = make([]wrappedSceneDTO, 0, len(wr.Scenes))
	for _, sc := range wr.Scenes {
		out.Scenes = append(out.Scenes, wrappedSceneDTO{ID: sc.ID, Visible: sc.Visible, Data: toSceneData(sc.Data)})
	}
	return out
}

// toSceneData maps one scene's payload to its camelCase wire object.
func toSceneData(data any) any {
	switch d := data.(type) {
	case service.CoverData:
		return map[string]any{"year": d.Year, "label": d.Label}
	case service.HeadlineData:
		return map[string]any{"moments": d.Moments}
	case service.ThemesData:
		top := make([]map[string]any, 0, len(d.Top))
		for _, t := range d.Top {
			top = append(top, map[string]any{"slug": t.Slug, "name": t.Name, "pct": t.Pct})
		}
		return map[string]any{"top": top}
	case service.PlanData:
		return map[string]any{
			"planned": d.Planned, "done": d.Done, "completion": d.Completion,
			"slipped": d.Slipped, "pulledIn": d.PulledIn, "netDrift": d.NetDrift, "dropped": d.Dropped,
		}
	case service.OSSData:
		return map[string]any{"prs": d.PRs, "repos": d.Repos, "topRepo": d.TopRepo}
	case service.BuiltData:
		chips := d.Chips
		if chips == nil {
			chips = []string{}
		}
		return map[string]any{"projects": d.Projects, "roles": d.Roles, "chips": chips}
	case service.RhythmData:
		months := d.Months
		if months == nil {
			months = []int{}
		}
		return map[string]any{"months": months, "loudest": d.Loudest, "quarter": d.Quarter}
	case service.CardData:
		return map[string]any{
			"done": d.Done, "prs": d.PRs, "projects": d.Projects, "moments": d.Moments, "topTheme": d.TopTheme,
		}
	default:
		return nil
	}
}
