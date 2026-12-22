package v4

import (
	"errors"

	"github.com/grafana/ai-sdk/ai-gateway/internal/execution"
)

type safeErrorCategory uint8

const (
	safeInvalidRequest safeErrorCategory = iota + 1
	safeBYOKCredentials
	safeBYOKSelector
	safeGatewayControl
	safeModelNotFound
	safeRateLimit
	safeOverload
	safeFailedDependency
	safeUpstream
	safeTimeout
	safeCancellation
	safeInternal
	safePermission
	safeBYOKDiscovery
	safeProviderStream
	safeUnavailable
	safeCatalogConfiguration
)

type safeError struct {
	category safeErrorCategory
	reason   requestFailureReason
}

var safeCategories = [...]safeErrorCategory{
	execution.CategoryInvalidRequest:       safeInvalidRequest,
	execution.CategoryBYOKCredentials:      safeBYOKCredentials,
	execution.CategoryBYOKSelector:         safeBYOKSelector,
	execution.CategoryGatewayControl:       safeGatewayControl,
	execution.CategoryModelNotFound:        safeModelNotFound,
	execution.CategoryPermission:           safePermission,
	execution.CategoryRateLimit:            safeRateLimit,
	execution.CategoryOverload:             safeOverload,
	execution.CategoryFailedDependency:     safeFailedDependency,
	execution.CategoryUpstream:             safeUpstream,
	execution.CategoryTimeout:              safeTimeout,
	execution.CategoryCancellation:         safeCancellation,
	execution.CategoryInternal:             safeInternal,
	execution.CategoryProviderStream:       safeProviderStream,
	execution.CategoryUnavailable:          safeUnavailable,
	execution.CategoryCatalogConfiguration: safeCatalogConfiguration,
}

func safeErrorFor(category execution.Category, reason execution.Reason) safeError {
	if int(category) >= len(safeCategories) || safeCategories[category] == 0 {
		return safeError{category: safeInternal}
	}
	value := safeError{category: safeCategories[category]}
	switch reason {
	case execution.ReasonReservedProviderOptions:
		value.reason = policyReservedProviderOptions
	case execution.ReasonProtectedCallHeader:
		value.reason = policyProtectedCallHeader
	case execution.ReasonRoutingControls:
		value.reason = routingControls
	case execution.ReasonNoCandidates:
		value.reason = routingNoCandidates
	case execution.ReasonAttemptBound:
		value.reason = routingAttemptBound
	case execution.ReasonFallbackModel:
		value.reason = routingFallbackModel
	case execution.ReasonBedrockSessionToken:
		value.reason = byokBedrockSessionToken
	case execution.ReasonResponseStorage:
		value.reason = responseStorage
	}
	return value
}

// extensionOutcome reports a category that only extension outcomes produce in
// a stream: a denial or a fail-closed failure. Neither carries a native
// failure summary.
func (value safeError) extensionOutcome() bool {
	return value.category == safePermission || value.category == safeUnavailable
}

func safeErrorFromResolution(err error) safeError {
	return safeErrorFor(execution.ClassifySelection(err))
}

func safeErrorFromProvider(err error) safeError {
	category := execution.ClassifyProvider(err)
	if category == execution.CategoryInvalidRequest && errors.Is(err, execution.ErrResponseStorage) {
		return safeErrorFor(category, execution.ReasonResponseStorage)
	}
	return safeErrorFor(category, execution.ReasonNone)
}

func safeErrorFromStreamProvider(err error) safeError {
	return safeErrorFor(execution.ClassifyStreamPart(err), execution.ReasonNone)
}
