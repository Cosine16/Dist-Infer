package inference_test

import (
	"context"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/inference"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/node/runtime"
)

type testBackend struct {
	t     *testing.T
	calls int
}

func (b *testBackend) Execute(ctx context.Context, id, public string, node config.Instance, req runtime.ChatRequest) (runtime.ChatCompletion, *runtime.Failure, bool) {
	b.calls++
	if id != "first" || public != "chat" || node.ID != "board" || req.Model != "private" || req.Temperature == nil || *req.Temperature != 0 || req.MaxTokens != nil {
		b.t.Fatalf("unexpected backend call: %s %s %s %+v", id, public, node.ID, req)
	}
	return runtime.ChatCompletion{}, &runtime.Failure{Kind: "backend_unavailable", Status: 502}, true
}

func TestChatRejectsUnknownModelAndDemotesAfterOneAttempt(t *testing.T) {
	cfg := config.Config{
		Instances: []config.Instance{{ID: "board", MaxConcurrency: 1, URL: "http://localhost/chat", HealthURL: "http://localhost/health"}},
		Models:    []config.Model{{ID: "chat", QueueCapacity: 1, QueueTimeout: config.Duration{Duration: 50 * time.Millisecond}, Backends: []config.ModelBackend{{InstanceID: "board", BackendModel: "private"}}}},
	}
	ctx := context.Background()
	checker := scheduler.NewHealthChecker(cfg, func(context.Context, string) bool { return true })
	backend := &testBackend{t: t}
	service := inference.Service{State: scheduler.NewDispatchState(cfg, checker), Backend: backend}
	checker.ProbeOnce(ctx)
	unknown := service.Chat(ctx, "unknown", runtime.ChatRequest{Model: "missing"})
	if unknown.Rejected == nil || unknown.Rejected.Kind != "model_not_found" || unknown.Attempt.Dispatched || backend.calls != 0 {
		t.Fatalf("unknown model: %+v", unknown)
	}
	zero := 0.0
	req := runtime.ChatRequest{Model: "chat", Temperature: &zero}
	first := service.Chat(ctx, "first", req)
	if first.Rejected != nil || first.Failed == nil || first.Failed.Kind != "backend_unavailable" || !first.Attempt.Dispatched || first.Attempt.Model != "chat" || first.Attempt.Instance != "board" {
		t.Fatalf("first attempt: %+v", first)
	}
	next := service.Chat(ctx, "next", req)
	if next.Rejected == nil || next.Rejected.Kind != "queue_timeout" || next.Attempt.Dispatched || backend.calls != 1 {
		t.Fatalf("after demotion: %+v, calls=%d", next, backend.calls)
	}
}
