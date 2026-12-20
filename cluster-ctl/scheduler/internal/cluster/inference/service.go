// Package inference coordinates a single chat request independently of its ingress protocol.
package inference

import (
	"context"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/node/runtime"
)

// Backend executes one mapped request without retrying. The final return value
// asks the scheduler to demote the selected instance on release. Implementations
// must support concurrent calls and return only sanitized failures.
type Backend interface {
	Execute(ctx context.Context, requestID, publicModel string, instance config.Instance, request runtime.ChatRequest) (runtime.ChatCompletion, *runtime.Failure, bool)
}

// Service shares one dispatch state across concurrent requests. Both fields are
// required and must remain unchanged while serving requests.
type Service struct {
	Target  string // Optional instance pin. Empty selects normal service scheduling.
	State   *scheduler.DispatchState
	Backend Backend
}

// Attempt describes one request for access logging. Dispatched means execution
// began, not that the backend received the request or returned successfully.
type Attempt struct {
	Model, Instance                 string
	Dispatched                      bool
	DebugWait, QueueWait, Execution time.Duration
}

// Result contains a completion on success, otherwise either a pre-dispatch
// rejection or an execution failure, never both.
type Result struct {
	Attempt    Attempt
	Completion runtime.ChatCompletion
	Rejected   *scheduler.Rejection
	Failed     *runtime.Failure
}

// Chat accepts a validated public request and an ID unique among active calls.
// Only the copy sent to the backend receives the instance-specific model name.
func (s Service) Chat(ctx context.Context, id string, request runtime.ChatRequest) Result {
	model := request.Model
	var result Result
	attempt := &result.Attempt
	attempt.Model = model
	attempt.QueueWait, result.Rejected = s.State.Dispatch(ctx, id, model, s.Target, func(instance config.Instance, mapped string) (bool, string) {
		request.Model = mapped
		attempt.Instance = instance.ID
		attempt.Dispatched = true
		started := time.Now()
		var demote bool
		result.Completion, result.Failed, demote = s.Backend.Execute(ctx, id, model, instance, request)
		attempt.Execution = time.Since(started)
		if result.Failed != nil {
			return demote, result.Failed.Outcome()
		}
		return demote, "completed"
	})
	return result
}
