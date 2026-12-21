package scheduler

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

func newMetricsState(capacity int) *DispatchState {
	state := NewDispatchState(config.Config{
		Instances: []config.Instance{{
			ID:             "gpu-a",
			URL:            "http://192.0.2.10/v1/chat/completions",
			MaxConcurrency: capacity,
		}},
		Models: []config.Model{{
			ID:            "chat",
			Backends:      []config.ModelBackend{{InstanceID: "gpu-a", BackendModel: "private-model"}},
			QueueCapacity: 1,
			QueueTimeout:  config.Duration{Duration: time.Second},
		}},
	})
	state.ObserveProbe(context.Background(), "gpu-a", func() (bool, string) {
		return true, ""
	})
	return state
}

func onlyMetrics(t *testing.T, state *DispatchState) InstanceMetrics {
	t.Helper()
	view := state.Observe()
	if len(view.BackendInstances) != 1 {
		t.Fatalf("backend instances = %d, want 1", len(view.BackendInstances))
	}
	return view.BackendInstances[0].Metrics
}

func TestInstanceMetricsDurationsZeroAndFreshness(t *testing.T) {
	state := newMetricsState(1)
	current := time.Date(2026, 12, 21, 12, 0, 0, 0, time.FixedZone("test", 8*60*60))
	state.now = func() time.Time {
		return current
	}

	empty := onlyMetrics(t, state)
	if empty.Running != 0 || empty.Succeeded != 0 || empty.Failed != 0 || empty.Canceled != 0 {
		t.Fatalf("initial metrics = %+v", empty)
	}
	if empty.AverageUS != nil || empty.LastUS != nil || empty.UpdatedAt != nil || empty.Stale {
		t.Fatalf("initial sample must be empty and fresh: %+v", empty)
	}

	_, rejected := state.Dispatch(context.Background(), "zero", "chat", "", func(config.Instance, string) (bool, string) {
		running := onlyMetrics(t, state)
		if running.Running != 1 || running.Succeeded != 0 || running.LastUS != nil {
			t.Errorf("metrics during callback = %+v", running)
		}
		return false, "completed"
	})
	if rejected != nil {
		t.Fatal(rejected)
	}
	zero := onlyMetrics(t, state)
	if zero.AverageUS == nil || *zero.AverageUS != 0 || zero.LastUS == nil || *zero.LastUS != 0 {
		t.Fatalf("measured zero was not preserved: %+v", zero)
	}
	if zero.UpdatedAt == nil || !zero.UpdatedAt.Equal(current) || zero.UpdatedAt.Location() != time.UTC {
		t.Fatalf("zero updated_at = %v", zero.UpdatedAt)
	}

	// Mutating one observation must not alter scheduler state or later views.
	*zero.AverageUS = 99
	*zero.LastUS = 99
	zero.Succeeded = 99
	if got := onlyMetrics(t, state); *got.AverageUS != 0 || *got.LastUS != 0 || got.Succeeded != 1 {
		t.Fatalf("observation aliases mutable state: %+v", got)
	}

	current = current.Add(2 * time.Second)
	_, rejected = state.Dispatch(context.Background(), "timed", "chat", "", func(config.Instance, string) (bool, string) {
		current = current.Add(1500 * time.Microsecond)
		return false, "completed"
	})
	if rejected != nil {
		t.Fatal(rejected)
	}
	metrics := onlyMetrics(t, state)
	if metrics.Succeeded != 2 || metrics.AverageUS == nil || *metrics.AverageUS != 750 || metrics.LastUS == nil || *metrics.LastUS != 1500 {
		t.Fatalf("duration metrics = %+v", metrics)
	}
	completed := *metrics.UpdatedAt
	current = completed.Add(time.Minute - time.Nanosecond)
	if metrics = onlyMetrics(t, state); metrics.Stale {
		t.Fatal("sample became stale before 60 seconds")
	}
	current = current.Add(time.Nanosecond)
	metrics = onlyMetrics(t, state)
	if !metrics.Stale || !state.available("gpu-a") {
		t.Fatalf("old sample must not be a health verdict: %+v", metrics)
	}
}

func TestInstanceMetricsOutOfOrderCompletion(t *testing.T) {
	latest := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	var metrics instanceMetrics
	metrics.record("completed", executionResult{completed: latest, elapsed: 2 * time.Millisecond})
	metrics.record("canceled", executionResult{completed: latest.Add(-time.Second), elapsed: 4 * time.Millisecond})

	view := metrics.observe(0, latest.Add(metricsStaleAfter-time.Nanosecond))
	if view.Succeeded != 1 || view.Canceled != 1 || view.Failed != 0 {
		t.Errorf("out-of-order outcome counts = %+v", view)
	}
	if view.AverageUS == nil || *view.AverageUS != 3000 {
		t.Errorf("out-of-order average_us = %v, want 3000", view.AverageUS)
	}
	if view.LastUS == nil || *view.LastUS != 2000 {
		t.Errorf("out-of-order last_us = %v, want 2000", view.LastUS)
	}
	if view.UpdatedAt == nil || !view.UpdatedAt.Equal(latest) {
		t.Errorf("out-of-order updated_at = %v, want %v", view.UpdatedAt, latest)
	}
	if view.Stale {
		t.Error("latest completion must determine freshness")
	}
}

func TestInstanceMetricsOutcomeKindsAreExclusive(t *testing.T) {
	tests := []struct {
		kind                        string
		demote                      bool
		succeeded, failed, canceled uint64
		timeouts, unavailable       uint64
	}{
		{kind: "completed", succeeded: 1},
		{kind: "backend_error", failed: 1},
		{kind: "backend_timeout", demote: true, failed: 1, timeouts: 1},
		{kind: "backend_unavailable", demote: true, failed: 1, unavailable: 1},
		{kind: "canceled", canceled: 1},
	}
	for _, test := range tests {
		t.Run(test.kind, func(t *testing.T) {
			state := newMetricsState(1)
			_, rejected := state.Dispatch(context.Background(), "outcome", "chat", "", func(config.Instance, string) (bool, string) {
				return test.demote, test.kind
			})
			if rejected != nil {
				t.Fatal(rejected)
			}
			metrics := onlyMetrics(t, state)
			got := []uint64{metrics.Succeeded, metrics.Failed, metrics.Canceled, metrics.Timeouts, metrics.Unavailable}
			want := []uint64{test.succeeded, test.failed, test.canceled, test.timeouts, test.unavailable}
			if !slices.Equal(got, want) || metrics.Running != 0 || metrics.LastUS == nil {
				t.Fatalf("outcome metrics = %+v, want counts %v", metrics, want)
			}
			state.ObserveProbe(context.Background(), "gpu-a", func() (bool, string) {
				return false, ""
			})
			afterProbe := onlyMetrics(t, state)
			if !slices.Equal(got, []uint64{afterProbe.Succeeded, afterProbe.Failed, afterProbe.Canceled, afterProbe.Timeouts, afterProbe.Unavailable}) {
				t.Fatalf("probe or demotion changed counts: before %+v, after %+v", metrics, afterProbe)
			}
		})
	}
}

func TestInstanceMetricsQueueDenialAndConcurrentRelease(t *testing.T) {
	state := newMetricsState(1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	open := func() {
		releaseOnce.Do(func() { close(release) })
	}
	t.Cleanup(open)
	started := make(chan struct{})
	holderDone := make(chan *Rejection, 1)
	go func() {
		_, rejected := state.Dispatch(context.Background(), "holder", "chat", "", func(config.Instance, string) (bool, string) {
			close(started)
			<-release
			return false, "completed"
		})
		holderDone <- rejected
	}()
	<-started

	queuedCtx, cancelQueued := context.WithCancel(context.Background())
	queuedCalls := atomic.Int32{}
	queuedDone := make(chan *Rejection, 1)
	go func() {
		_, rejected := state.Dispatch(queuedCtx, "queued", "chat", "", func(config.Instance, string) (bool, string) {
			queuedCalls.Add(1)
			return false, "completed"
		})
		queuedDone <- rejected
	}()
	deadline := time.Now().Add(3 * time.Second)
	for state.QueueDepth("chat") != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if state.QueueDepth("chat") != 1 {
		t.Fatal("request did not enter the queue")
	}
	_, denied := state.Dispatch(context.Background(), "denied", "chat", "", func(config.Instance, string) (bool, string) {
		t.Error("queue-denied request executed")
		return false, "completed"
	})
	if denied == nil || denied.Kind != "queue_full" {
		t.Fatalf("queue denial = %v", denied)
	}
	cancelQueued()
	if rejected := <-queuedDone; rejected == nil || rejected.Kind != "backend_unavailable" {
		t.Fatalf("queued cancellation = %v", rejected)
	}
	open()
	if rejected := <-holderDone; rejected != nil {
		t.Fatal(rejected)
	}
	if queuedCalls.Load() != 0 {
		t.Fatal("canceled waiter executed")
	}
	metrics := onlyMetrics(t, state)
	if metrics.Running != 0 || metrics.Succeeded != 1 || metrics.Failed != 0 || metrics.Canceled != 0 {
		t.Fatalf("pre-execution outcomes changed metrics: %+v", metrics)
	}

	const total = 16
	concurrent := newMetricsState(total)
	begin := make(chan struct{}, total)
	finish := make(chan struct{})
	var finishOnce sync.Once
	finishAll := func() {
		finishOnce.Do(func() { close(finish) })
	}
	t.Cleanup(finishAll)
	var calls sync.WaitGroup
	calls.Add(total)
	for index := 0; index < total; index++ {
		go func(index int) {
			defer calls.Done()
			id := fmt.Sprintf("concurrent-%d", index)
			_, rejected := concurrent.Dispatch(context.Background(), id, "chat", "", func(config.Instance, string) (bool, string) {
				begin <- struct{}{}
				<-finish
				return false, "completed"
			})
			if rejected != nil {
				t.Errorf("%s rejected: %v", id, rejected)
			}
		}(index)
	}
	for index := 0; index < total; index++ {
		<-begin
	}
	if running := onlyMetrics(t, concurrent); running.Running != total || running.Succeeded != 0 {
		t.Fatalf("concurrent running metrics = %+v", running)
	}
	finishAll()
	calls.Wait()
	if completed := onlyMetrics(t, concurrent); completed.Running != 0 || completed.Succeeded != total || completed.Failed != 0 || completed.Canceled != 0 {
		t.Fatalf("concurrent completed metrics = %+v", completed)
	}
}

func TestInstanceMetricsManagedLifecycle(t *testing.T) {
	state := NewDispatchState(config.Config{})
	row := Managed{ID: "managed-a", URL: "http://192.0.2.20/v1/chat/completions", Model: "chat", Capacity: 1}
	state.Reconcile("node-a", []Managed{row}, nil)
	_, rejected := state.Dispatch(context.Background(), "managed", "chat", "", func(config.Instance, string) (bool, string) {
		return false, "completed"
	})
	if rejected != nil {
		t.Fatal(rejected)
	}
	state.Reconcile("node-a", []Managed{row}, nil)
	if metrics := onlyMetrics(t, state); metrics.Succeeded != 1 {
		t.Fatalf("same-instance sync reset metrics: %+v", metrics)
	}

	replacement := row
	replacement.URL = "http://192.0.2.21/v1/chat/completions"
	state.Reconcile("node-a", []Managed{replacement}, nil)
	if metrics := onlyMetrics(t, state); metrics.Succeeded != 0 || metrics.LastUS != nil || metrics.UpdatedAt != nil {
		t.Fatalf("replacement retained old metrics: %+v", metrics)
	}
	state.RemoveNode("node-a")
	if instances := state.Observe().BackendInstances; len(instances) != 0 {
		t.Fatalf("removed instance remains visible: %+v", instances)
	}
	state.Reconcile("node-a", []Managed{replacement}, nil)
	if metrics := onlyMetrics(t, state); metrics.Succeeded != 0 || metrics.LastUS != nil {
		t.Fatalf("re-added instance retained old metrics: %+v", metrics)
	}
}
