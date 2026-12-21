package transport

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncTraceLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncTraceLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncTraceLog) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func performTracedRequest(h http.Handler, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Trace-ID", "caller-secret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func decodeTraceLogs(t *testing.T, output string) map[string]map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(output))
	records := make(map[string]map[string]any)
	for {
		var record map[string]any
		err := decoder.Decode(&record)
		if err == io.EOF {
			return records
		}
		if err != nil {
			t.Fatalf("decode logs: %v; logs = %s", err, output)
		}
		id, _ := record["request_id"].(string)
		if id == "" || records[id] != nil {
			t.Fatalf("missing or duplicate request log %q: %v", id, record)
		}
		records[id] = record
	}
}

func readTraceSummary(t *testing.T, h http.Handler, id string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tracePath, nil))
	var list struct {
		Requests []map[string]any `json:"requests"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("recent traces: %d %s", w.Code, w.Body)
	}
	for _, summary := range list.Requests {
		if summary["id"] == id {
			return summary
		}
	}
	t.Fatalf("trace %q missing from recent requests: %s", id, w.Body)
	return nil
}

func checkTraceResult(t *testing.T, h http.Handler, response *httptest.ResponseRecorder, logs *syncTraceLog, status int, outcome string, queueMeasured, dispatched bool, forbidden ...string) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, status, response.Body)
	}
	id := response.Header().Get("X-Request-ID")
	session := response.Header().Get("X-Monitor-Session")
	if matched, _ := regexp.MatchString(`^req-[0-9a-f]{16}$`, id); !matched {
		t.Fatalf("request ID = %q", id)
	}
	if matched, _ := regexp.MatchString(`^[0-9a-f]{32}$`, session); !matched {
		t.Fatalf("monitor session = %q", session)
	}
	traceID := session + "-" + id
	if got := response.Header().Get("X-Trace-ID"); got != traceID {
		t.Fatalf("trace header = %q, want %q", got, traceID)
	}
	detail := readTrace(t, h, id)
	summary := readTraceSummary(t, h, id)
	for name, row := range map[string]map[string]any{"detail": detail, "summary": summary} {
		if row["trace_id"] != traceID || row["outcome"] != outcome {
			t.Errorf("%s identity/outcome = %v", name, row)
		}
		if row["model"] != "" && row["model"] != publicModel {
			t.Errorf("%s model = %q", name, row["model"])
		}
	}

	record := decodeTraceLogs(t, logs.String())[id]
	if record == nil {
		t.Fatalf("missing completion log for %q: %s", id, logs.String())
	}
	if record["trace_id"] != traceID || record["outcome"] != outcome || record["session"] != session || record["status"] != float64(status) {
		t.Errorf("completion log = %v", record)
	}
	if record["model"] != "" && record["model"] != publicModel {
		t.Errorf("log model = %q", record["model"])
	}
	if _, ok := record["queue_ms"]; !ok {
		t.Error("completion log lost queue_ms")
	}
	queueUS, hasQueueUS := record["queue_us"].(float64)
	if queueMeasured {
		queueMS, ok := record["queue_ms"].(float64)
		if !hasQueueUS || !ok || queueUS < 0 || int64(queueUS)/1000 != int64(queueMS) {
			t.Errorf("queue timing = us %v, ms %v", record["queue_us"], record["queue_ms"])
		}
	} else if hasQueueUS {
		t.Errorf("unmeasured queue reported as %v", queueUS)
	}
	if dispatched {
		executionUS, hasUS := record["execution_us"].(float64)
		executionMS, hasMS := record["execution_ms"].(float64)
		if !hasUS || !hasMS || executionUS < 0 || int64(executionUS)/1000 != int64(executionMS) {
			t.Errorf("execution timing = us %v, ms %v", record["execution_us"], record["execution_ms"])
		}
		if record["backend_instance"] != "default" {
			t.Errorf("backend instance = %q", record["backend_instance"])
		}
	} else {
		for _, key := range []string{"execution_ms", "execution_us", "backend_instance"} {
			if _, ok := record[key]; ok {
				t.Errorf("undispatched log contains %s: %v", key, record[key])
			}
		}
	}

	detailJSON, _ := json.Marshal(detail)
	summaryJSON, _ := json.Marshal(summary)
	publicOutput := logs.String() + response.Body.String() + string(detailJSON) + string(summaryJSON)
	for _, secret := range append(forbidden, "private prompt", backendModel, "caller-secret", "secret-path", "private backend failure") {
		if strings.Contains(publicOutput, secret) {
			t.Errorf("public output contains %q: %s", secret, publicOutput)
		}
	}
}

func TestTraceResponseLogAndSummaryOutcomes(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		backend := newHealthBackend(t)
		backend.setChat(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("X-Trace-ID"); got != "" {
				t.Errorf("backend received new trace header %q", got)
			}
			normalChat(w, r)
		})
		var logs syncTraceLog
		h := newTestHandler(testConfig(backend.server.URL), &logs)
		response := performTracedRequest(h, validRequestBody)
		checkTraceResult(t, h, response, &logs, http.StatusOK, "completed", true, true, backend.server.URL)
	})

	t.Run("early rejection", func(t *testing.T) {
		var logs syncTraceLog
		h := newTestHandler(testConfig("http://127.0.0.1:8081"), &logs)
		response := performRequest(h, "{")
		checkTraceResult(t, h, response, &logs, http.StatusBadRequest, "validation_rejected", false, false)
	})
	t.Run("unknown model rejection", func(t *testing.T) {
		var logs syncTraceLog
		h := newTestHandler(testConfig("http://127.0.0.1:8081"), &logs)
		body := strings.Replace(validRequestBody, publicModel, "secret-path", 1)
		response := performRequest(h, body)
		checkTraceResult(t, h, response, &logs, http.StatusNotFound, "validation_rejected", true, false)
	})
	t.Run("backend failure", func(t *testing.T) {
		backend := newHealthBackend(t)
		backend.setChat(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "private backend failure "+backendModel, http.StatusInternalServerError)
		})
		var logs syncTraceLog
		h := newTestHandler(testConfig(backend.server.URL), &logs)
		response := performRequest(h, validRequestBody)
		checkTraceResult(t, h, response, &logs, http.StatusInternalServerError, "backend_error", true, true, backend.server.URL)
	})
	t.Run("backend timeout", func(t *testing.T) {
		backend := newHealthBackend(t)
		backend.setChat(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		})
		cfg := testConfig(backend.server.URL)
		cfg.ExecutionTimeout.Duration = 25 * time.Millisecond
		var logs syncTraceLog
		h := newTestHandler(cfg, &logs)
		response := performRequest(h, validRequestBody)
		checkTraceResult(t, h, response, &logs, http.StatusGatewayTimeout, "backend_timeout", true, true, backend.server.URL)
		record := decodeTraceLogs(t, logs.String())[response.Header().Get("X-Request-ID")]
		if executionUS := record["execution_us"].(float64); executionUS < 10000 {
			t.Errorf("execution_us = %v, want measured timeout delay", executionUS)
		}
	})
}

func TestTraceLogMeasuresRealQueueDelay(t *testing.T) {
	backend := newHealthBackend(t)
	gate := newTestGate(t)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		gate.wait()
		normalChat(w, r)
	})
	var logs syncTraceLog
	h := newTestHandler(testConfig(backend.server.URL), &logs)
	holder := startGatedRequest(h, validRequestBody)
	waitFor(t, "holder executing", func() bool { return backend.chatCalls.Load() == 1 })
	queued := startGatedRequest(h, validRequestBody)
	waitFor(t, "request queued", func() bool { return performMonitorStatus(t, h).Waiting[publicModel] == 1 })
	time.Sleep(20 * time.Millisecond)
	gate.open()
	if response := <-holder; response.Code != http.StatusOK {
		t.Fatal(response.Body)
	}
	response := <-queued
	checkTraceResult(t, h, response, &logs, http.StatusOK, "completed", true, true, backend.server.URL)
	record := decodeTraceLogs(t, logs.String())[response.Header().Get("X-Request-ID")]
	if queueUS := record["queue_us"].(float64); queueUS < 15000 {
		t.Errorf("queue_us = %v, want measured queue delay", queueUS)
	}
}

func TestTraceIDsAcrossHandlersAndRestart(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:8081")
	var logs [2]syncTraceLog
	handlers := []http.Handler{
		newTestHandler(cfg, &logs[0]),
		newTestHandler(cfg, &logs[1]),
	}
	const requestsPerHandler = 8
	responses := make([][]*httptest.ResponseRecorder, len(handlers))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for handlerIndex, h := range handlers {
		responses[handlerIndex] = make([]*httptest.ResponseRecorder, requestsPerHandler)
		for requestIndex := 0; requestIndex < requestsPerHandler; requestIndex++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				responses[handlerIndex][requestIndex] = performRequest(h, "{")
			}()
		}
	}
	close(start)
	wg.Wait()

	seen := make(map[string]bool)
	for handlerIndex, h := range handlers {
		requestIDs := make(map[string]bool)
		for _, response := range responses[handlerIndex] {
			checkTraceResult(t, h, response, &logs[handlerIndex], http.StatusBadRequest, "validation_rejected", false, false)
			id := response.Header().Get("X-Request-ID")
			traceID := response.Header().Get("X-Trace-ID")
			if requestIDs[id] || seen[traceID] {
				t.Fatalf("duplicate request or global trace ID: %q %q", id, traceID)
			}
			requestIDs[id] = true
			seen[traceID] = true
		}
	}
	if len(seen) != 2*requestsPerHandler {
		t.Fatalf("global trace count = %d", len(seen))
	}

	var restartLogs syncTraceLog
	restartedHandler := newTestHandler(cfg, &restartLogs)
	restarted := performRequest(restartedHandler, "{")
	id := restarted.Header().Get("X-Request-ID")
	var previous *httptest.ResponseRecorder
	for _, response := range responses[0] {
		if response.Header().Get("X-Request-ID") == id {
			previous = response
			break
		}
	}
	if previous == nil {
		t.Fatalf("restarted request ID %q was not reused", id)
	}
	if restarted.Header().Get("X-Monitor-Session") == previous.Header().Get("X-Monitor-Session") ||
		restarted.Header().Get("X-Trace-ID") == previous.Header().Get("X-Trace-ID") || seen[restarted.Header().Get("X-Trace-ID")] {
		t.Fatalf("restart reused trace identity: before %q, after %q", previous.Header(), restarted.Header())
	}
	checkTraceResult(t, restartedHandler, restarted, &restartLogs, http.StatusBadRequest, "validation_rejected", false, false)
}
