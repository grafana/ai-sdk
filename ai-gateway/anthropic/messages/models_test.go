package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
)

type fakeLister struct {
	list  func(context.Context) ([]catalog.ModelInfo, error)
	calls int
}

func (f *fakeLister) ListModels(ctx context.Context) ([]catalog.ModelInfo, error) {
	f.calls++
	return f.list(ctx)
}

func listing(infos ...catalog.ModelInfo) *fakeLister {
	return &fakeLister{list: func(context.Context) ([]catalog.ModelInfo, error) { return infos, nil }}
}

func numberedModels(count int) []catalog.ModelInfo {
	infos := make([]catalog.ModelInfo, count)
	for i := range infos {
		infos[i] = catalog.ModelInfo{ID: fmt.Sprintf("model-%03d", i), Name: "Model"}
	}
	return infos
}

func serveModels(t *testing.T, lister catalog.ModelLister, query string) *httptest.ResponseRecorder {
	t.Helper()
	handler, err := NewModels(lister)
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodGet, ModelsPath+query, nil)
	request.Header.Set("Anthropic-Version", "2023-06-01")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func pageIDs(t *testing.T, response *httptest.ResponseRecorder) (ids []string, hasMore bool, firstID, lastID *string) {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		HasMore bool    `json:"has_more"`
		FirstID *string `json:"first_id"`
		LastID  *string `json:"last_id"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list))
	for _, entry := range list.Data {
		ids = append(ids, entry.ID)
	}
	return ids, list.HasMore, list.FirstID, list.LastID
}

func TestNewModels_RequiresALister(t *testing.T) {
	handler, err := NewModels(nil)
	require.Error(t, err)
	assert.Nil(t, handler)
}

func TestModels_Format(t *testing.T) {
	lister := listing(
		catalog.ModelInfo{ID: "team-model", Name: "Team <model> & co", Description: "Shared by the team", Aliases: []string{"team", "claude-team"}},
		catalog.ModelInfo{ID: "claude/org/new"},
	)
	response := serveModels(t, lister, "?limit=1000")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	assert.Empty(t, response.Header().Get("Location"))
	assert.Contains(t, response.Body.String(), `"display_name":"Team <model> & co"`)
	assert.JSONEq(t, `{
		"data": [
			{"id":"claude-team","type":"model","display_name":"claude-team","description":"Shared by the team","created_at":"1970-01-01T00:00:00Z","lifecycle":"active","capabilities":null,"line":null,"max_input_tokens":null,"max_tokens":null,"deprecated_at":null,"retires_at":null},
			{"id":"claude/org/new","type":"model","display_name":"claude/org/new","created_at":"1970-01-01T00:00:00Z","lifecycle":"active","capabilities":null,"line":null,"max_input_tokens":null,"max_tokens":null,"deprecated_at":null,"retires_at":null},
			{"id":"team","type":"model","display_name":"team","description":"Shared by the team","created_at":"1970-01-01T00:00:00Z","lifecycle":"active","capabilities":null,"line":null,"max_input_tokens":null,"max_tokens":null,"deprecated_at":null,"retires_at":null},
			{"id":"team-model","type":"model","display_name":"Team <model> & co","description":"Shared by the team","created_at":"1970-01-01T00:00:00Z","lifecycle":"active","capabilities":null,"line":null,"max_input_tokens":null,"max_tokens":null,"deprecated_at":null,"retires_at":null}
		],
		"first_id": "claude-team",
		"has_more": false,
		"last_id": "team-model"
	}`, response.Body.String())
}

func TestModels_SelectFormat(t *testing.T) {
	for _, tc := range []struct {
		name, header, value, query string
		wantAnthropic              bool
	}{
		{name: "no version header", query: "?limit=1"},
		{name: "ignored Anthropic cursors and malformed query", query: "?limit=%zz&after_id=a&before_id=z"},
		{name: "case-insensitive header", header: "aNtHrOpIc-VeRsIoN", value: "2023-06-01", query: "?limit=1", wantAnthropic: true},
		{name: "empty version", header: "Anthropic-Version", query: "?limit=1", wantAnthropic: true},
		{name: "unknown version", header: "Anthropic-Version", value: "future", query: "?limit=1", wantAnthropic: true},
		{name: "beta alone", header: "Anthropic-Beta", value: "custom", query: "?limit=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, err := NewModels(listing(catalog.ModelInfo{
				ID: "team-model", Name: "Team model", Description: "Catalog metadata", Aliases: []string{"team", "alias"},
			}))
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodGet, ModelsPath+tc.query, nil)
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			require.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
			assert.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
			assert.Equal(t, "Anthropic-Version", resp.Header().Get("Vary"))
			if tc.wantAnthropic {
				ids, hasMore, _, _ := pageIDs(t, resp)
				assert.Equal(t, []string{"alias"}, ids)
				assert.True(t, hasMore)
				return
			}
			assert.JSONEq(t, `{"object":"list","data":[
				{"id":"alias","object":"model","created":0,"owned_by":"grafana-ai-gateway"},
				{"id":"team","object":"model","created":0,"owned_by":"grafana-ai-gateway"},
				{"id":"team-model","object":"model","created":0,"owned_by":"grafana-ai-gateway"}
			]}`, resp.Body.String())
		})
	}
}

func TestModels_EmptyCatalog(t *testing.T) {
	for _, tc := range []struct {
		name  string
		infos []catalog.ModelInfo
	}{
		{"nil listing", nil},
		{"empty listing", []catalog.ModelInfo{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := serveModels(t, listing(tc.infos...), "?limit=1000")
			assert.Equal(t, http.StatusOK, response.Code)
			assert.Equal(t, `{"data":[],"first_id":null,"has_more":false,"last_id":null}`, response.Body.String())
		})
	}
}

func TestModels_Limit(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		want        int
		hasMore     bool
	}{
		{"default is 20", "", defaultModelsLimit, true},
		{"explicit", "?limit=3", 3, true},
		{"one", "?limit=1", 1, true},
		{"maximum covers every model", "?limit=1000", 30, false},
		{"exact fit", "?limit=30", 30, false},
		{"unrelated parameters are ignored", "?beta=true&limit=2&lifecycle=retired", 2, true},
		{"the lifecycle filter in bracket form is ignored", "?limit=2&lifecycle%5B%5D=retired&lifecycle%5B%5D=deprecated", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids, hasMore, _, _ := pageIDs(t, serveModels(t, listing(numberedModels(30)...), tc.query))
			assert.Len(t, ids, tc.want)
			assert.Equal(t, tc.hasMore, hasMore)
		})
	}

	for _, query := range []string{"?limit=0", "?limit=-1", "?limit=1001", "?limit=abc", "?limit=", "?limit=1.5", "?limit=99999999999999999999"} {
		t.Run("invalid "+query, func(t *testing.T) {
			lister := listing(numberedModels(3)...)
			response := serveModels(t, lister, query)
			assert.Equal(t, http.StatusBadRequest, response.Code)
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			assert.JSONEq(t, `{"type":"error","error":{"type":"invalid_request_error","message":"invalid or unsupported request"}}`, response.Body.String())
			assert.Zero(t, lister.calls, "an invalid request lists nothing")
		})
	}
}

func TestModels_CatalogLargerThanTheMaximumPage(t *testing.T) {
	const maxDiscoveryModels = 1024
	lister := listing(numberedModels(maxDiscoveryModels)...)
	ids, hasMore, _, lastID := pageIDs(t, serveModels(t, lister, "?limit=1000"))
	assert.Len(t, ids, maxModelsLimit)
	assert.True(t, hasMore)
	require.NotNil(t, lastID)
	next, hasMore, _, _ := pageIDs(t, serveModels(t, lister, "?limit=1000&after_id="+*lastID))
	assert.Len(t, next, maxDiscoveryModels-maxModelsLimit)
	assert.False(t, hasMore)

	handler, err := NewModels(lister)
	require.NoError(t, err)
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, ModelsPath, nil))
	all, _, _, _ := pageIDs(t, resp)
	assert.Len(t, all, maxDiscoveryModels)
}

func TestModels_Cursors(t *testing.T) {
	lister := listing(numberedModels(7)...)
	for _, tc := range []struct {
		name, query string
		want        []string
		hasMore     bool
	}{
		{"first page", "?limit=3", []string{"model-000", "model-001", "model-002"}, true},
		{"after a cursor", "?limit=3&after_id=model-002", []string{"model-003", "model-004", "model-005"}, true},
		{"last page", "?limit=3&after_id=model-005", []string{"model-006"}, false},
		{"after the last", "?limit=3&after_id=model-006", nil, false},
		{"before a cursor", "?limit=3&before_id=model-004", []string{"model-001", "model-002", "model-003"}, true},
		{"first page backwards", "?limit=3&before_id=model-003", []string{"model-000", "model-001", "model-002"}, false},
		{"short page backwards", "?limit=3&before_id=model-002", []string{"model-000", "model-001"}, false},
		{"before the first", "?limit=3&before_id=model-000", nil, false},
		{"unknown cursor positions by ID", "?limit=2&after_id=model-0035", []string{"model-004", "model-005"}, true},
		{"unknown cursor backwards", "?limit=2&before_id=model-0035", []string{"model-002", "model-003"}, true},
		{"cursor past every ID", "?after_id=zzz", nil, false},
		{"empty cursor is absent", "?limit=2&after_id=", []string{"model-000", "model-001"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids, hasMore, firstID, lastID := pageIDs(t, serveModels(t, lister, tc.query))
			assert.Equal(t, tc.want, ids)
			assert.Equal(t, tc.hasMore, hasMore)
			if len(tc.want) == 0 {
				assert.Nil(t, firstID)
				assert.Nil(t, lastID)
				return
			}
			require.NotNil(t, firstID)
			require.NotNil(t, lastID)
			assert.Equal(t, tc.want[0], *firstID)
			assert.Equal(t, tc.want[len(tc.want)-1], *lastID)
		})
	}

	for _, query := range []string{"?after_id=model-001&before_id=model-005", "?limit=2%zz", "?%zz=1"} {
		t.Run("invalid "+query, func(t *testing.T) {
			before := lister.calls
			response := serveModels(t, lister, query)
			assert.Equal(t, http.StatusBadRequest, response.Code)
			assert.Equal(t, before, lister.calls)
		})
	}
}

func TestModels_ListingFailures(t *testing.T) {
	const private = "sentinel-provider-detail"
	for _, tc := range []struct {
		name   string
		err    error
		status int
		typ    string
	}{
		{"catalog configuration", fmt.Errorf("%s: %w", private, execution.ErrCatalogConfiguration), http.StatusFailedDependency, "api_error"},
		{"other failure", errors.New(private), http.StatusInternalServerError, "api_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := serveModels(t, &fakeLister{list: func(context.Context) ([]catalog.ModelInfo, error) { return nil, tc.err }}, "")
			assert.Equal(t, tc.status, response.Code)
			assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			assert.Contains(t, response.Body.String(), `"type":"`+tc.typ+`"`)
			assert.NotContains(t, response.Body.String(), private)
		})
	}

	t.Run("panicking listing", func(t *testing.T) {
		response := serveModels(t, &fakeLister{list: func(context.Context) ([]catalog.ModelInfo, error) { panic(private) }}, "")
		assert.Equal(t, http.StatusInternalServerError, response.Code)
		assert.JSONEq(t, `{"type":"error","error":{"type":"api_error","message":"internal error"}}`, response.Body.String())
		assert.NotContains(t, response.Body.String(), private)
	})

	t.Run("canceled request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		handler, err := NewModels(&fakeLister{list: func(ctx context.Context) ([]catalog.ModelInfo, error) { return nil, ctx.Err() }})
		require.NoError(t, err)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, ModelsPath, nil))
		assert.Empty(t, response.Body.String())
	})
}

func TestModels_OfficialGoClient(t *testing.T) {
	infos := []catalog.ModelInfo{
		{ID: "claude-main", Name: "Main", Aliases: []string{"claude-alias"}},
		{ID: "claude-other", Name: "Other"},
		{ID: "claude-third", Name: "Third"},
	}
	handler, err := NewModels(listing(infos...))
	require.NoError(t, err)
	var requested []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		requested = append(requested, r.URL.Query())
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	client := anthropicsdk.NewClient(option.WithBaseURL(server.URL), option.WithAuthToken("token"), option.WithMaxRetries(0))

	t.Run("forward pagination", func(t *testing.T) {
		requested = nil
		var ids []string
		pager := client.Models.ListAutoPaging(t.Context(), anthropicsdk.ModelListParams{Limit: anthropicsdk.Int(2)})
		for pager.Next() {
			model := pager.Current()
			assert.Equal(t, "model", string(model.Type))
			assert.Equal(t, "active", string(model.Lifecycle))
			assert.NotEmpty(t, model.DisplayName)
			assert.Zero(t, model.CreatedAt.Unix())
			ids = append(ids, model.ID)
		}
		require.NoError(t, pager.Err())
		assert.Equal(t, []string{"claude-alias", "claude-main", "claude-other", "claude-third"}, ids)
		require.Len(t, requested, 2)
		assert.Equal(t, "claude-main", requested[1].Get("after_id"))
	})

	t.Run("backward pagination", func(t *testing.T) {
		requested = nil
		page, err := client.Models.List(t.Context(), anthropicsdk.ModelListParams{Limit: anthropicsdk.Int(2), BeforeID: anthropicsdk.String("claude-third")})
		require.NoError(t, err)
		require.Len(t, page.Data, 2)
		assert.Equal(t, []string{"claude-main", "claude-other"}, []string{page.Data[0].ID, page.Data[1].ID})
		assert.True(t, page.HasMore)
		next, err := page.GetNextPage()
		require.NoError(t, err)
		require.NotNil(t, next)
		assert.Equal(t, "claude-alias", next.Data[0].ID)
		assert.False(t, next.HasMore)
		assert.Equal(t, "claude-main", requested[1].Get("before_id"))
	})

	t.Run("claude code request", func(t *testing.T) {
		page, err := client.Models.List(t.Context(), anthropicsdk.ModelListParams{Limit: anthropicsdk.Int(1000)})
		require.NoError(t, err)
		assert.Len(t, page.Data, 4)
		assert.False(t, page.HasMore)
	})
}
