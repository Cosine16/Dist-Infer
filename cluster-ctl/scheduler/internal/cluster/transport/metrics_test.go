package transport

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/discovery"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/node/runtime"
)

type metricsBackendFunc func(context.Context, string, string, config.Instance, runtime.ChatRequest) (runtime.ChatCompletion, *runtime.Failure, bool)

func (f metricsBackendFunc) Execute(ctx context.Context, id, model string, instance config.Instance, request runtime.ChatRequest) (runtime.ChatCompletion, *runtime.Failure, bool) {
	return f(ctx, id, model, instance, request)
}

func TestMonitorMetricsUseExecutionOutcomesWithoutPrivateData(t *testing.T) {
	tests := []struct {
		name        string
		failure     *runtime.Failure
		demote      bool
		status      int
		outcome     string
		succeeded   uint64
		failed      uint64
		canceled    uint64
		timeouts    uint64
		unavailable uint64
	}{
		{name: "success", status: http.StatusOK, outcome: "completed", succeeded: 1},
		{
			name: "backend error", status: http.StatusInternalServerError, outcome: "backend_error", failed: 1,
			failure: &runtime.Failure{Status: http.StatusInternalServerError, Kind: "backend_error", Message: "backend returned an error"},
		},
		{
			name: "backend timeout", status: http.StatusGatewayTimeout, outcome: "backend_timeout", demote: true, failed: 1, timeouts: 1,
			failure: &runtime.Failure{Status: http.StatusGatewayTimeout, Kind: "backend_timeout", Message: "backend execution timed out"},
		},
		{
			name: "backend unavailable", status: http.StatusBadGateway, outcome: "backend_unavailable", demote: true, failed: 1, unavailable: 1,
			failure: &runtime.Failure{Status: http.StatusBadGateway, Kind: "backend_unavailable", Message: "backend is unavailable"},
		},
		{
			name: "canceled", status: http.StatusBadGateway, outcome: "canceled", canceled: 1,
			failure: &runtime.Failure{Status: http.StatusBadGateway, Kind: "backend_unavailable", Message: "request was canceled", Canceled: true},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := testConfig("http://192.0.2.10:8081/v1/chat/completions")
			state := scheduler.NewDispatchState(cfg)
			registry := discovery.New(cfg, state)
			state.ObserveProbe(context.Background(), "default", func() (bool, string) {
				return true, ""
			})
			backend := metricsBackendFunc(func(_ context.Context, _ string, _ string, instance config.Instance, request runtime.ChatRequest) (runtime.ChatCompletion, *runtime.Failure, bool) {
				if instance.ID != "default" || request.Model != backendModel {
					t.Errorf("private mapping was not selected correctly: %s %s", instance.ID, request.Model)
				}
				if test.failure != nil {
					return runtime.ChatCompletion{}, test.failure, test.demote
				}
				return runtime.ChatCompletion{Model: publicModel}, nil, false
			})
			handler := NewHandler(cfg, state, registry, backend, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			response := performRequest(handler, validRequestBody)
			if response.Code != test.status {
				t.Fatalf("chat status = %d, body = %s", response.Code, response.Body.String())
			}
			if test.failure != nil && responseErrorType(t, response.Body.Bytes()) != test.failure.Kind {
				t.Fatalf("chat error = %s, want %s", response.Body.String(), test.failure.Kind)
			}

			status := performMonitorStatus(t, handler)
			if len(status.BackendInstances) != 1 {
				t.Fatalf("backend instances = %+v", status.BackendInstances)
			}
			metrics := status.BackendInstances[0].Metrics
			got := []uint64{metrics.Succeeded, metrics.Failed, metrics.Canceled, metrics.Timeouts, metrics.Unavailable}
			want := []uint64{test.succeeded, test.failed, test.canceled, test.timeouts, test.unavailable}
			for index := range got {
				if got[index] != want[index] {
					t.Fatalf("metrics = %+v, want counts %v", metrics, want)
				}
			}
			if metrics.Running != 0 || metrics.AverageUS == nil || metrics.LastUS == nil || metrics.UpdatedAt == nil {
				t.Fatalf("completed execution sample is incomplete: %+v", metrics)
			}
			if len(status.Events) < 2 || status.Events[1].Kind != test.outcome || status.Events[1].Instance != "default" {
				t.Fatalf("execution event = %+v, want %s", status.Events, test.outcome)
			}
			body := response.Body.String()
			for _, private := range []string{cfg.Instances[0].URL, backendModel, "private prompt"} {
				if strings.Contains(body, private) {
					t.Errorf("chat response contains private data %q", private)
				}
			}
			statusResponse := httptest.NewRecorder()
			statusRequest := httptest.NewRequest(http.MethodGet, "/api/v1/monitor/status", nil)
			handler.ServeHTTP(statusResponse, statusRequest)
			for _, private := range []string{cfg.Instances[0].URL, backendModel, "private prompt"} {
				if strings.Contains(statusResponse.Body.String(), private) {
					t.Errorf("monitor contains private data %q: %s", private, statusResponse.Body.String())
				}
			}
		})
	}
}
