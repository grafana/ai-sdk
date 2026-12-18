package messages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
)

// ModelsPath is the catalog model-list endpoint; the host supplies authentication.
const ModelsPath = "/v1/models"

const (
	defaultModelsLimit     = 20
	maxModelsLimit         = 1000
	unknownCreatedAt       = "1970-01-01T00:00:00Z"
	anthropicVersionHeader = "Anthropic-Version"
)

var errListingPanicked = errors.New("anthropic messages: listing models panicked")

type modelType string

const modelTypeModel modelType = "model"

type modelLifecycle string

const modelLifecycleActive modelLifecycle = "active"

// modelInfo is one List Models entry. Every field the API always returns is
// present; those the catalog does not know are null. Description is the one
// field Anthropic's API does not return, which Claude Code shows in its picker.
type modelInfo struct {
	ID             string         `json:"id"`
	Type           modelType      `json:"type"`
	DisplayName    string         `json:"display_name"`
	Description    string         `json:"description,omitempty"`
	CreatedAt      string         `json:"created_at"`
	Lifecycle      modelLifecycle `json:"lifecycle"`
	Capabilities   *struct{}      `json:"capabilities"`
	Line           *string        `json:"line"`
	MaxInputTokens *int64         `json:"max_input_tokens"`
	MaxTokens      *int64         `json:"max_tokens"`
	DeprecatedAt   *string        `json:"deprecated_at"`
	RetiresAt      *string        `json:"retires_at"`
}

type modelList struct {
	Data    []modelInfo `json:"data"`
	FirstID *string     `json:"first_id"`
	HasMore bool        `json:"has_more"`
	LastID  *string     `json:"last_id"`
}

type modelsHandler struct{ lister catalog.ModelLister }

// NewModels constructs a List Models adapter over the host's model lister. It
// serves IDs and aliases in ascending order: the Anthropic format with
// pagination when Anthropic-Version is present, and the unpaginated OpenAI
// format otherwise. The host owns the method, path and access decision.
func NewModels(lister catalog.ModelLister) (http.Handler, error) {
	if lister == nil {
		return nil, errors.New("anthropic messages: model lister is nil")
	}
	return &modelsHandler{lister: lister}, nil
}

func (h *modelsHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Vary", anthropicVersionHeader)
	anthropic := len(req.Header.Values(anthropicVersionHeader)) > 0
	var page modelPage
	if anthropic {
		var ok bool
		page, ok = parseModelPage(req.URL.RawQuery)
		if !ok {
			WriteError(w, http.StatusBadRequest)
			return
		}
	}
	infos, err := h.listModels(req.Context())
	if err != nil {
		writeModelsError(w, req, err)
		return
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if anthropic {
		err = encoder.Encode(page.list(modelRows(infos)))
	} else {
		err = encoder.Encode(openAIList(infos))
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(bytes.TrimSuffix(encoded.Bytes(), []byte("\n")))
}

func (h *modelsHandler) listModels(ctx context.Context) (infos []catalog.ModelInfo, err error) {
	defer func() {
		if recover() != nil {
			infos, err = nil, errListingPanicked
		}
	}()
	return h.lister.ListModels(ctx)
}

func writeModelsError(w http.ResponseWriter, req *http.Request, err error) {
	switch {
	case errors.Is(err, execution.ErrCatalogConfiguration):
		WriteError(w, http.StatusFailedDependency)
	case errors.Is(req.Context().Err(), context.Canceled):
	default:
		WriteError(w, http.StatusInternalServerError)
	}
}

func modelRows(infos []catalog.ModelInfo) []modelInfo {
	rows := make([]modelInfo, 0, len(infos))
	for _, info := range infos {
		name := info.Name
		if name == "" {
			name = info.ID
		}
		rows = append(rows, newModelInfo(info.ID, name, info.Description))
		for _, alias := range info.Aliases {
			rows = append(rows, newModelInfo(alias, alias, info.Description))
		}
	}
	slices.SortFunc(rows, func(a, b modelInfo) int { return strings.Compare(a.ID, b.ID) })
	return rows
}

func newModelInfo(id, displayName, description string) modelInfo {
	return modelInfo{ID: id, Type: modelTypeModel, DisplayName: displayName, Description: description, CreatedAt: unknownCreatedAt, Lifecycle: modelLifecycleActive}
}

// modelPage is a validated page request. Cursors compare IDs, so a cursor
// that no longer exists still positions the page.
type modelPage struct {
	limit             int
	afterID, beforeID string
}

func parseModelPage(rawQuery string) (modelPage, bool) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return modelPage{}, false
	}
	page := modelPage{limit: defaultModelsLimit, afterID: query.Get("after_id"), beforeID: query.Get("before_id")}
	if page.afterID != "" && page.beforeID != "" {
		return modelPage{}, false
	}
	if query.Has("limit") {
		limit, err := strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > maxModelsLimit {
			return modelPage{}, false
		}
		page.limit = limit
	}
	return page, true
}

// list returns the requested page of rows sorted by ID.
func (p modelPage) list(rows []modelInfo) modelList {
	var start, end int
	var hasMore bool
	if p.beforeID != "" {
		end = sort.Search(len(rows), func(i int) bool { return rows[i].ID >= p.beforeID })
		start = max(0, end-p.limit)
		hasMore = start > 0
	} else {
		start = sort.Search(len(rows), func(i int) bool { return rows[i].ID > p.afterID })
		end = min(len(rows), start+p.limit)
		hasMore = end < len(rows)
	}
	list := modelList{Data: rows[start:end:end], HasMore: hasMore}
	if len(list.Data) > 0 {
		list.FirstID, list.LastID = &list.Data[0].ID, &list.Data[len(list.Data)-1].ID
	}
	return list
}
