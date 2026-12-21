package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
)

const liveModel = "chat"

type liveClient struct {
	base  string
	admin string
	http  *http.Client
}

type liveInstance struct {
	Node    string
	ID      string
	RouteID string
}

type livePair struct {
	Instances [2]liveInstance
}

type liveChatResult struct {
	Status    int
	RequestID string
	Instance  string
	ErrorType string
	HasText   bool
	Err       error
}

func newLiveClient(t *testing.T, base, admin string) *liveClient {
	t.Helper()
	client := &liveClient{
		base:  strings.TrimRight(base, "/"),
		admin: admin,
		http: &http.Client{
			Transport: &http.Transport{},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	t.Cleanup(client.http.CloseIdleConnections)
	return client
}

func (c *liveClient) roundTrip(request *http.Request) (*http.Response, error) {
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request transport failed")
	}
	return response, nil
}

func (c *liveClient) jsonRequest(ctx context.Context, method, path, token string, body []byte, out any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, strings.NewReader(string(body)))
	if err != nil {
		return 0, fmt.Errorf("could not construct request")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.roundTrip(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if out != nil && response.StatusCode >= 200 && response.StatusCode < 300 {
		if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(out); err != nil {
			return response.StatusCode, fmt.Errorf("invalid JSON response")
		}
	}
	return response.StatusCode, nil
}

func (c *liveClient) monitor(ctx context.Context) (monitorStatus, error) {
	var snapshot monitorStatus
	status, err := c.jsonRequest(ctx, http.MethodGet, "/api/v1/monitor/status", "", nil, &snapshot)
	if err != nil {
		return monitorStatus{}, err
	}
	if status != http.StatusOK {
		return monitorStatus{}, fmt.Errorf("monitor returned HTTP %d", status)
	}
	return snapshot, nil
}

func (c *liveClient) chat(ctx context.Context, prompt string, maxTokens int, target string) liveChatResult {
	payload, err := json.Marshal(struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Temperature int `json:"temperature"`
		MaxTokens   int `json:"max_tokens"`
	}{Model: liveModel, Temperature: 0, MaxTokens: maxTokens, Messages: []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}{{Role: "user", Content: prompt}}})
	if err != nil {
		return liveChatResult{Err: fmt.Errorf("could not encode chat request")}
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/chat/completions", strings.NewReader(string(payload)))
	if err != nil {
		return liveChatResult{Err: fmt.Errorf("could not construct chat request")}
	}
	request.Header.Set("Content-Type", "application/json")
	if target != "" {
		request.Header.Set("X-Backend-Instance", target)
	}
	response, err := c.roundTrip(request)
	if err != nil {
		return liveChatResult{Err: err}
	}
	defer response.Body.Close()
	result := liveChatResult{Status: response.StatusCode, RequestID: response.Header.Get("X-Request-ID")}
	if result.Status == http.StatusOK {
		var reply struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&reply); err != nil {
			result.Err = fmt.Errorf("invalid chat response")
			return result
		}
		result.HasText = len(reply.Choices) > 0 && strings.TrimSpace(reply.Choices[0].Message.Content) != ""
		return result
	}
	var reply errorResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&reply); err != nil {
		result.Err = fmt.Errorf("invalid chat error response")
		return result
	}
	result.ErrorType = reply.Error.Type
	return result
}

func liveBackend(snapshot monitorStatus, routeID string) (scheduler.InstanceStatus, bool) {
	for _, backend := range snapshot.BackendInstances {
		if backend.InstanceID == routeID {
			return backend, true
		}
	}
	return scheduler.InstanceStatus{}, false
}

func livePairFromSnapshot(snapshot monitorStatus) (livePair, error) {
	backends := make(map[string]scheduler.InstanceStatus, len(snapshot.BackendInstances))
	for _, backend := range snapshot.BackendInstances {
		backends[backend.InstanceID] = backend
	}
	var instances []liveInstance
	seen := map[string]bool{}
	for _, device := range snapshot.Devices {
		node, ok := strings.CutPrefix(device.ID, "manager-")
		if !ok || node == "" {
			continue
		}
		for _, service := range device.Services {
			advertisesChat := false
			for _, model := range service.Models {
				advertisesChat = advertisesChat || model == liveModel
			}
			if !advertisesChat || seen[service.Instance] {
				continue
			}
			seen[service.Instance] = true
			prefix := "manager:" + node + ":"
			localID, ok := strings.CutPrefix(service.Instance, prefix)
			if !ok || localID == "" {
				return livePair{}, fmt.Errorf("managed instance identity is inconsistent")
			}
			backend, ok := backends[service.Instance]
			if !ok || !backend.Available || backend.Capacity != 1 {
				return livePair{}, fmt.Errorf("instance %s is not an available single-slot route", service.Instance)
			}
			instances = append(instances, liveInstance{Node: node, ID: localID, RouteID: service.Instance})
		}
	}
	if len(instances) != 2 {
		return livePair{}, fmt.Errorf("want two available managed chat instances, found %d", len(instances))
	}
	if instances[0].Node == instances[1].Node {
		return livePair{}, fmt.Errorf("chat instances belong to the same Manager")
	}
	sort.Slice(instances, func(i, j int) bool { return instances[i].RouteID < instances[j].RouteID })
	return livePair{Instances: [2]liveInstance{instances[0], instances[1]}}, nil
}

func requireLivePair(t *testing.T, client *liveClient) livePair {
	t.Helper()
	snapshot, err := client.monitor(context.Background())
	if err != nil {
		t.Fatalf("could not read monitor: %v", err)
	}
	pair, err := livePairFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return pair
}

func requireLiveChatOK(t *testing.T, result liveChatResult) liveChatResult {
	t.Helper()
	if result.Err != nil {
		t.Fatalf("chat failed: %v", result.Err)
	}
	if result.Status != http.StatusOK {
		t.Fatalf("chat returned HTTP %d %s", result.Status, result.ErrorType)
	}
	if !result.HasText {
		t.Fatal("chat returned empty content")
	}
	if result.RequestID == "" {
		t.Fatal("chat omitted X-Request-ID")
	}
	return result
}

func waitLiveCompletion(t *testing.T, client *liveClient, requestID string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		snapshot, err := client.monitor(context.Background())
		if err != nil {
			lastErr = err
		} else {
			for _, event := range snapshot.Events {
				if event.ID == requestID && event.Kind == "completed" && event.Model == liveModel && event.Instance != "" {
					t.Logf("%s completed on %s", requestID, event.Instance)
					return event.Instance
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("completion for %s was not observed: %v", requestID, lastErr)
	}
	t.Fatalf("completion for %s was not observed", requestID)
	return ""
}

// Run against an idle, managed-only Scheduler with two different Managers
// serving cluster model "chat". No administrative access or mutations needed.
func TestLiveManagedPair(t *testing.T) {
	base := os.Getenv("DIST_INFER_PAIR_URL")
	if base == "" {
		t.Skip("set DIST_INFER_PAIR_URL to run the two-host smoke test")
	}
	client := newLiveClient(t, base, "")
	pair := requireLivePair(t, client)
	allowed := map[string]bool{}
	counts := map[string]int{}
	for _, instance := range pair.Instances {
		allowed[instance.RouteID] = true
	}
	for i := 0; i < 6; i++ {
		result := requireLiveChatOK(t, client.chat(context.Background(), "What is the capital of France?", 32, ""))
		instance := waitLiveCompletion(t, client, result.RequestID)
		if !allowed[instance] {
			t.Fatalf("%s completed on unexpected instance %s", result.RequestID, instance)
		}
		counts[instance]++
	}
	for _, instance := range pair.Instances {
		if counts[instance.RouteID] != 3 {
			t.Fatalf("instance %s completed %d requests, want 3", instance.RouteID, counts[instance.RouteID])
		}
	}
}

func liveQueueObservation(snapshot monitorStatus, pair livePair) (bool, error) {
	totalJobs := 0
	for _, backend := range snapshot.BackendInstances {
		if len(backend.Jobs) > 1 {
			return false, fmt.Errorf("instance %s has %d executing jobs", backend.InstanceID, len(backend.Jobs))
		}
		totalJobs += len(backend.Jobs)
	}
	if totalJobs > 2 {
		return false, fmt.Errorf("monitor has %d executing jobs, want 2", totalJobs)
	}
	if snapshot.Waiting[liveModel] > 4 {
		return false, fmt.Errorf("monitor has %d waiting chat requests, want 4", snapshot.Waiting[liveModel])
	}
	if totalJobs != 2 || snapshot.Waiting[liveModel] != 4 {
		return false, nil
	}
	for _, instance := range pair.Instances {
		backend, ok := liveBackend(snapshot, instance.RouteID)
		if !ok || len(backend.Jobs) != 1 || backend.Jobs[0].Model != liveModel {
			return false, nil
		}
	}
	return true, nil
}

func TestLiveManagedPairConcurrent(t *testing.T) {
	base := os.Getenv("DIST_INFER_PAIR_URL")
	if base == "" {
		t.Skip("set DIST_INFER_PAIR_URL to run the two-host concurrency test")
	}
	client := newLiveClient(t, base, "")
	pair := requireLivePair(t, client)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const requestCount = 6
	start := make(chan struct{})
	results := make(chan liveChatResult, requestCount)
	for i := 0; i < requestCount; i++ {
		go func() {
			<-start
			results <- client.chat(ctx, "Write a short answer about distributed inference.", 32, "")
		}()
	}
	close(start)

	observed := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !observed {
		if len(results) == requestCount {
			break
		}
		snapshot, err := client.monitor(ctx)
		if err == nil {
			matched, queueErr := liveQueueObservation(snapshot, pair)
			if queueErr != nil {
				cancel()
				t.Fatalf("invalid queue state: %v", queueErr)
			}
			observed = matched
		}
		if !observed {
			time.Sleep(25 * time.Millisecond)
		}
	}
	if !observed {
		cancel()
		t.Fatal("queue behavior unverified: did not observe two executing jobs with at most one per instance and waiting[chat]=4; successful responses do not verify queueing")
	}
	t.Log("observed 2 executing jobs, at most 1 per instance, and waiting[chat]=4")

	timer := time.NewTimer(155 * time.Second)
	defer timer.Stop()
	counts := map[string]int{}
	for i := 0; i < requestCount; i++ {
		select {
		case result := <-results:
			result = requireLiveChatOK(t, result)
			result.Instance = waitLiveCompletion(t, client, result.RequestID)
			counts[result.Instance]++
		case <-timer.C:
			t.Fatal("concurrent chat requests did not finish")
		}
	}
	for _, instance := range pair.Instances {
		if counts[instance.RouteID] == 0 {
			t.Fatalf("instance %s completed no concurrent requests", instance.RouteID)
		}
	}
}
