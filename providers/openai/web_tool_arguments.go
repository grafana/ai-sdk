package openai

import (
	"encoding/json"
	"fmt"

	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"
)

type webSearchArgs struct {
	contextSize       responses.WebSearchToolSearchContextSize
	location          *webSearchLocation
	filters           *webSearchFilters
	externalWebAccess param.Opt[bool]
}

type webSearchLocation struct {
	city, country, region, timezone param.Opt[string]
}

type webSearchFilters struct {
	AllowedDomains []string `json:"allowed_domains,omitzero"`
	BlockedDomains []string `json:"blocked_domains,omitzero"`
}

func prepareWebSearchTool(tool provider.Tool) (responses.ToolUnionParam, error) {
	args, err := decodeWebSearchArgs(tool.Args, tool.ID == toolIDWebSearch)
	if err != nil {
		return responses.ToolUnionParam{}, fmt.Errorf("openai: invalid %s tool arguments: %w", tool.ID, err)
	}
	if tool.ID == toolIDWebSearchPreview {
		ws := responses.WebSearchPreviewToolParam{
			Type:              "web_search_preview",
			SearchContextSize: responses.WebSearchPreviewToolSearchContextSize(args.contextSize),
		}
		if loc := args.location; loc != nil {
			ws.UserLocation = responses.WebSearchPreviewToolUserLocationParam{
				Type: "approximate", City: loc.city, Country: loc.country, Region: loc.region, Timezone: loc.timezone,
			}
		}
		return responses.ToolUnionParam{OfWebSearchPreview: &ws}, nil
	}

	ws := responses.WebSearchToolParam{
		Type: "web_search", SearchContextSize: args.contextSize, ExternalWebAccess: args.externalWebAccess,
	}
	if loc := args.location; loc != nil {
		ws.UserLocation = responses.WebSearchToolUserLocationParam{
			Type: "approximate", City: loc.city, Country: loc.country, Region: loc.region, Timezone: loc.timezone,
		}
	}
	if args.filters != nil {
		ws.Filters = param.Override[responses.WebSearchToolFiltersParam](*args.filters)
	}
	return responses.ToolUnionParam{OfWebSearch: &ws}, nil
}

func decodeWebSearchArgs(fields map[string]json.RawMessage, fullSearch bool) (webSearchArgs, error) {
	var err error
	var args webSearchArgs
	if size := readWebSearchArg[responses.WebSearchToolSearchContextSize](fields, "searchContextSize", "searchContextSize", &err); size != nil {
		switch *size {
		case responses.WebSearchToolSearchContextSizeLow, responses.WebSearchToolSearchContextSizeMedium, responses.WebSearchToolSearchContextSizeHigh:
			args.contextSize = *size
		default:
			return args, fmt.Errorf("searchContextSize must be low, medium or high")
		}
	}
	if raw := readWebSearchArg[map[string]json.RawMessage](fields, "userLocation", "userLocation", &err); raw != nil {
		locationType := readWebSearchArg[string](*raw, "type", "userLocation.type", &err)
		if locationType == nil || *locationType != "approximate" {
			return args, fmt.Errorf("userLocation.type must be approximate")
		}
		args.location = &webSearchLocation{
			city:     webSearchOpt(readWebSearchArg[string](*raw, "city", "userLocation.city", &err)),
			country:  webSearchOpt(readWebSearchArg[string](*raw, "country", "userLocation.country", &err)),
			region:   webSearchOpt(readWebSearchArg[string](*raw, "region", "userLocation.region", &err)),
			timezone: webSearchOpt(readWebSearchArg[string](*raw, "timezone", "userLocation.timezone", &err)),
		}
	}
	if fullSearch {
		args.externalWebAccess = webSearchOpt(readWebSearchArg[bool](fields, "externalWebAccess", "externalWebAccess", &err))
		if raw := readWebSearchArg[map[string]json.RawMessage](fields, "filters", "filters", &err); raw != nil {
			args.filters = &webSearchFilters{
				AllowedDomains: decodeWebSearchDomains(*raw, "allowedDomains", &err),
				BlockedDomains: decodeWebSearchDomains(*raw, "blockedDomains", &err),
			}
		}
	}
	return args, err
}

func readWebSearchArg[T any](fields map[string]json.RawMessage, key, path string, err *error) *T {
	raw, ok := fields[key]
	if !ok || *err != nil {
		return nil
	}
	var value *T
	if decodeErr := json.Unmarshal(raw, &value); decodeErr != nil || value == nil {
		*err = fmt.Errorf("%s has an invalid type or is null", path)
		return nil
	}
	return value
}

func decodeWebSearchDomains(fields map[string]json.RawMessage, key string, err *error) []string {
	path := "filters." + key
	values := readWebSearchArg[[]*string](fields, key, path, err)
	if values == nil {
		return nil
	}
	domains := make([]string, 0, len(*values))
	for i, value := range *values {
		if value == nil {
			*err = fmt.Errorf("%s[%d] must be a string", path, i)
			return nil
		}
		domains = append(domains, *value)
	}
	return domains
}

func webSearchOpt[T comparable](value *T) param.Opt[T] {
	if value == nil {
		return param.Opt[T]{}
	}
	return param.NewOpt(*value)
}
