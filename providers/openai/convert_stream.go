package openai

import (
	"context"
	"errors"
	"net/http"

	"github.com/grafana/ai-sdk/internal/sse"
	"github.com/grafana/ai-sdk/internal/streamrecover"
	"github.com/grafana/ai-sdk/provider"
	"github.com/openai/openai-go/v4/responses"
)

func consumeStream(ctx context.Context, items <-chan responseStreamItem, buffered []responseStreamItem, ch chan<- provider.StreamPart, warnings []provider.Warning, br buildResult, requestBody responses.ResponseNewParams, response *http.Response, generateID func() string, providerName string, diagnostics *hostedToolDiagnostics) {
	protectCredentials := diagnostics != nil && diagnostics.protected()
	parts := make(chan provider.StreamPart, 1)
	go func() {
		defer close(parts)
		defer streamrecover.Recover(func() { parts <- streamrecover.Part() })
		consumeStreamParts(ctx, items, buffered, parts, warnings, br, requestBody, response, generateID, providerName)
	}()
	for {
		select {
		case part, ok := <-parts:
			if !ok {
				return
			}
			if protectCredentials {
				if part.APICallError != nil {
					part.APICallError = diagnostics.safeAPIError(part.APICallError)
				}
				if part.Type == provider.PartResponseMeta && response != nil {
					part.ResponseHeaders = flattenHeaders(diagnostics.safeHeaders(response.Header))
				}
				if part.Type == provider.PartFinish {
					part.ProviderMetadata = nil
					part.FinishReason.Raw = ""
					part.Usage.Raw = nil
				}
			}
			select {
			case ch <- part:
			case <-ctx.Done():
				drainProviderStreamParts(parts)
				return
			}
		case <-ctx.Done():
			drainProviderStreamParts(parts)
			return
		}
	}
}

func consumeStreamParts(ctx context.Context, items <-chan responseStreamItem, buffered []responseStreamItem, ch chan<- provider.StreamPart, warnings []provider.Warning, br buildResult, requestBody responses.ResponseNewParams, response *http.Response, generateID func() string, providerName string) {
	adapter := newStreamAdapter(warnings, br, requestBody, response, generateID, providerName)

	adapter.startEmitted = true
	ch <- provider.StreamPart{Type: provider.PartStreamStart, Warnings: warnings}

	handle := func(item responseStreamItem) bool {
		if item.hasRaw {
			ch <- provider.StreamPart{Type: provider.PartRaw, RawValue: item.rawValue}
		}
		if item.recoverable {
			retryable := false
			adapter.recordStreamError("")
			ch <- provider.StreamPart{Type: provider.PartError, APICallError: provider.NewAPICallError(provider.APICallErrorOptions{
				Message: item.err.Error(), Cause: item.err, IsRetryable: &retryable,
				Stream: &provider.StreamErrorDetails{Origin: provider.StreamErrorDecode},
			})}
			return true
		}
		if item.err != nil {
			if errors.Is(item.err, streamrecover.ErrPanic) {
				ch <- streamrecover.Part()
				return false
			}
			apiErr := wrapStreamTransportError(item.err, requestBody, response, true)
			adapter.recordStreamError("error")
			part := provider.StreamPart{Type: provider.PartError, APICallError: apiErr}
			if apiErr.Stream == nil {
				apiErr.Stream = &provider.StreamErrorDetails{Origin: provider.StreamErrorTransport}
			}
			if apiErr.Stream.Origin != provider.StreamErrorProvider {
				part.Disposition = provider.StreamFatalFailure
			}
			ch <- part
			return !errors.Is(item.err, sse.ErrEventTooLarge)
		}
		if item.startupErr != nil {
			adapter.emitErrorEvent(wrapStreamTransportError(item.startupErr, requestBody, response, true), ch)
		} else if item.event != nil {
			adapter.handleEvent(*item.event, ch)
		}
		return true
	}
	for _, item := range buffered {
		if !handle(item) {
			return
		}
	}
	for item := range items {
		if !handle(item) {
			return
		}
	}
	if ctx.Err() == nil {
		adapter.flush(ch)
	}
}

func drainProviderStreamParts(parts <-chan provider.StreamPart) {
	go func() {
		for range parts {
		}
	}()
}
