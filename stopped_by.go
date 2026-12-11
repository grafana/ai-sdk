package aisdk

import "github.com/grafana/ai-sdk/provider"

// StoppedBy identifies why an invocation ended its tool loop, independently of
// the final model call's finish reason.
type StoppedBy string

const (
	// StoppedByModel means the model finished without calls that continue the loop,
	// including a final answer, truncated output, or an interrupted model call.
	StoppedByModel StoppedBy = "model"
	// StoppedByStopCondition means a stop condition prevented another step.
	StoppedByStopCondition StoppedBy = "stop-condition"
	// StoppedByToolWithoutExecute means a client tool call needs an external result.
	StoppedByToolWithoutExecute StoppedBy = "tool-without-execute"
	// StoppedByApproval means a tool call needs a nonautomatic approval.
	StoppedByApproval StoppedBy = "approval"
)

// StoppedBy returns why the invocation ended its tool loop. It blocks until the
// stream completes, without consuming events on the caller's behalf.
// An aborted invocation returns the empty cause and its recorded abort error.
// A failure before normal finalization returns the empty cause and its stream
// error. Normally finalized streams return a cause; use Err for any separately
// reported stream errors.
func (r *StreamTextResult) StoppedBy() (StoppedBy, error) {
	r.Wait()
	if r.abortErr != nil {
		return "", r.abortErr
	}
	if r.stoppedBy == "" {
		return "", r.firstError
	}
	return r.stoppedBy, nil
}

func modelStoppedBy(step StepResult) StoppedBy {
	for _, approval := range step.ToolApprovalRequests {
		if !approval.IsAutomatic {
			return StoppedByApproval
		}
	}
	return StoppedByModel
}

func pendingToolCallStoppedBy(step StepResult) StoppedBy {
	if step.FinishReason.Unified != provider.FinishReasonStop && step.FinishReason.Unified != provider.FinishReasonToolCalls {
		return StoppedByModel
	}
	if modelStoppedBy(step) == StoppedByApproval {
		return StoppedByApproval
	}
	return StoppedByToolWithoutExecute
}
