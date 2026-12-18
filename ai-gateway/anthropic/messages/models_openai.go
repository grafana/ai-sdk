package messages

import (
	"slices"
	"strings"

	"github.com/grafana/ai-sdk/ai-gateway/catalog"
)

type openAIObject string

const (
	openAIObjectList  openAIObject = "list"
	openAIObjectModel openAIObject = "model"
)

type openAIModel struct {
	ID      string       `json:"id"`
	Object  openAIObject `json:"object"`
	Created int64        `json:"created"`
	OwnedBy string       `json:"owned_by"`
}

type openAIModelList struct {
	Object openAIObject  `json:"object"`
	Data   []openAIModel `json:"data"`
}

func openAIList(infos []catalog.ModelInfo) openAIModelList {
	rows := make([]openAIModel, 0, len(infos))
	for _, info := range infos {
		row := openAIModel{ID: info.ID, Object: openAIObjectModel, OwnedBy: "grafana-ai-gateway"}
		rows = append(rows, row)
		for _, alias := range info.Aliases {
			row.ID = alias
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b openAIModel) int { return strings.Compare(a.ID, b.ID) })
	return openAIModelList{Object: openAIObjectList, Data: rows}
}
