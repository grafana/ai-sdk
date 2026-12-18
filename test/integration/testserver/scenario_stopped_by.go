package main

import (
	"context"
	"errors"
	"net/http"

	aisdk "github.com/grafana/ai-sdk"
	"github.com/grafana/ai-sdk/provider"
)

func init() {
	for _, abort := range []bool{false, true} {
		name := "stopped-by-model"
		if abort {
			name = "stopped-by-step-abort"
		}
		registerScenario(name, func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithCancelCause(r.Context())
			defer cancel(nil)
			opts := []aisdk.StreamOption{aisdk.WithModelMessages(provider.UserText("hello"))}
			if abort {
				opts = append(opts, aisdk.OnStepFinish(func(aisdk.OnStepFinishState) {
					cancel(errors.New("stopped after completed step"))
				}))
			}
			result := aisdk.StreamText(ctx, &simpleTextModel{}, opts...)
			if err := aisdk.WriteUIMessageStream(w, result); err != nil && r.Context().Err() == nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		})
	}
}
