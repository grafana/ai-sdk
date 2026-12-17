//go:build conformance

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/grafana/ai-sdk/providers/grafana"
	"github.com/grafana/ai-sdk/test/conformance"
)

type operation string

const (
	operationExecute operation = "execute"
	operationCompare operation = "compare"
)

type request struct {
	Operation operation                  `json:"operation"`
	Directory string                     `json:"directory"`
	TestCase  conformance.TestCase       `json:"testCase"`
	BaseURL   string                     `json:"baseURL"`
	Token     string                     `json:"token"`
	ModelID   string                     `json:"modelID"`
	Result    conformance.ScenarioResult `json:"result"`
	Requests  []struct {
		conformance.RequestSnapshot
		BodyJSON *string `json:"bodyJSON"`
	} `json:"requests"`
	Gateway                 bool     `json:"gateway"`
	OperatorResponsesBodies []string `json:"operatorResponsesBodies"`
}

func run() error {
	var input request
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		return err
	}
	var value any
	switch input.Operation {
	case operationCompare:
		requests := make([]conformance.RequestSnapshot, len(input.Requests))
		for i, captured := range input.Requests {
			if captured.BodyJSON == nil {
				return fmt.Errorf("request %d is missing its captured body", i)
			}
			requests[i] = captured.RequestSnapshot
			requests[i].Body = nil
			if body := strings.Trim(*captured.BodyJSON, " \t\r\n"); body != "" {
				requests[i].Body = json.RawMessage(body)
			}
		}
		errors, err := conformance.CompareScenario(input.TestCase, input.Result, requests, input.Gateway, input.OperatorResponsesBodies)
		if err != nil {
			return err
		}
		value = errors
	case operationExecute:
		cfg, err := conformance.LoadConfig(input.Directory + "/config.yaml")
		if err != nil {
			return err
		}
		client, err := grafana.NewWithServiceAccountToken(grafana.ServiceAccountConfig{BaseURL: input.BaseURL, Token: input.Token})
		if err != nil {
			return err
		}
		model, err := client.LanguageModel(input.ModelID)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		value, err = conformance.ExecuteScenario(ctx, cfg, input.TestCase.Provider, model)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown operation %q", input.Operation)
	}
	return json.NewEncoder(os.Stdout).Encode(value)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
