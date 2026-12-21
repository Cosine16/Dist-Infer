package transport

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"
)

type liveManagerInstance struct {
	ID      string `json:"id"`
	Desired bool   `json:"desired"`
	Status  string `json:"status"`
}

type liveTask struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func liveInstancePath(instance liveInstance) string {
	return "/api/v1/nodes/" + url.PathEscape(instance.Node) + "/instances/" + url.PathEscape(instance.ID)
}

func (c *liveClient) managerInstance(instance liveInstance) (liveManagerInstance, error) {
	var current liveManagerInstance
	status, err := c.jsonRequest(context.Background(), http.MethodGet, liveInstancePath(instance), c.admin, nil, &current)
	if err != nil {
		return liveManagerInstance{}, err
	}
	if status != http.StatusOK {
		return liveManagerInstance{}, fmt.Errorf("instance %s read returned HTTP %d", instance.RouteID, status)
	}
	return current, nil
}

func (c *liveClient) managerTask(instance liveInstance, taskID string) (liveTask, error) {
	var task liveTask
	path := "/api/v1/nodes/" + url.PathEscape(instance.Node) + "/tasks/" + url.PathEscape(taskID)
	status, err := c.jsonRequest(context.Background(), http.MethodGet, path, c.admin, nil, &task)
	if err != nil {
		return liveTask{}, err
	}
	if status != http.StatusOK {
		return liveTask{}, fmt.Errorf("task read for %s returned HTTP %d", instance.RouteID, status)
	}
	return task, nil
}

func (c *liveClient) managerAction(instance liveInstance, action string, force bool) (liveTask, error) {
	path := liveInstancePath(instance) + "/" + action
	if force {
		path += "?force=true"
	}
	var task liveTask
	status, err := c.jsonRequest(context.Background(), http.MethodPost, path, c.admin, nil, &task)
	if err != nil {
		return liveTask{}, err
	}
	if status != http.StatusOK && status != http.StatusAccepted {
		return liveTask{}, fmt.Errorf("%s for %s returned HTTP %d", action, instance.RouteID, status)
	}
	if task.ID == "" {
		return liveTask{}, fmt.Errorf("%s for %s omitted task ID", action, instance.RouteID)
	}
	return task, nil
}

func requireLiveAction(t *testing.T, client *liveClient, instance liveInstance, action string, force bool) liveTask {
	t.Helper()
	task, err := client.managerAction(instance, action, force)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func waitLiveTask(t *testing.T, client *liveClient, instance liveInstance, taskID string) {
	t.Helper()
	deadline := time.Now().Add(200 * time.Second)
	for time.Now().Before(deadline) {
		task, err := client.managerTask(instance, taskID)
		if err != nil {
			t.Fatal(err)
		}
		switch task.Status {
		case "completed":
			return
		case "failed", "canceled":
			t.Fatalf("lifecycle task for %s ended with status %s", instance.RouteID, task.Status)
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("lifecycle task for %s did not complete", instance.RouteID)
}

func requireLiveDesired(t *testing.T, client *liveClient, instance liveInstance, desired bool) {
	t.Helper()
	current, err := client.managerInstance(instance)
	if err != nil {
		t.Fatal(err)
	}
	if current.ID != instance.ID || current.Desired != desired {
		t.Fatalf("instance %s has desired=%t, want %t", instance.RouteID, current.Desired, desired)
	}
}

func waitLiveInstanceState(t *testing.T, client *liveClient, instance liveInstance, desired bool, status string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		current, err := client.managerInstance(instance)
		if err == nil && current.Desired == desired && current.Status == status {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("instance %s did not reach desired=%t status=%s", instance.RouteID, desired, status)
}

func restoreLivePair(t *testing.T, client *liveClient, pair livePair) {
	t.Helper()
	deadline := time.Now().Add(210 * time.Second)
	running := map[string]bool{}
	for time.Now().Before(deadline) {
		for _, instance := range pair.Instances {
			if running[instance.RouteID] {
				continue
			}
			current, err := client.managerInstance(instance)
			if err == nil && current.Desired && current.Status == "running" {
				running[instance.RouteID] = true
				continue
			}
			_, _ = client.managerAction(instance, "start", false)
		}
		if len(running) == len(pair.Instances) {
			t.Log("lifecycle cleanup restored both instances to running")
			return
		}
		time.Sleep(time.Second)
	}
	t.Error("lifecycle cleanup did not restore both instances to running")
}

func waitLiveRoutesAvailable(t *testing.T, client *liveClient, pair livePair) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := client.monitor(context.Background())
		if err == nil {
			available := true
			for _, instance := range pair.Instances {
				backend, ok := liveBackend(snapshot, instance.RouteID)
				available = available && ok && backend.Available && backend.Capacity == 1
			}
			if available {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("both managed chat routes did not become available")
}

func waitLiveNoAvailableRoutes(t *testing.T, client *liveClient, pair livePair) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := client.monitor(context.Background())
		if err == nil {
			available := false
			for _, instance := range pair.Instances {
				backend, ok := liveBackend(snapshot, instance.RouteID)
				available = available || ok && backend.Available
			}
			if !available {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("restart outage unverified: both managed chat routes did not become unavailable")
}

func waitLiveRouteAbsent(t *testing.T, client *liveClient, instance liveInstance) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := client.monitor(context.Background())
		if err == nil {
			if _, found := liveBackend(snapshot, instance.RouteID); !found {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("instance %s remained in Monitor after its final lease", instance.RouteID)
}

func waitLiveJob(t *testing.T, client *liveClient, instance liveInstance, result <-chan liveChatResult) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-result:
			t.Fatal("lifecycle stop unverified: long request finished before its executing job was observed")
		default:
		}
		snapshot, err := client.monitor(context.Background())
		if err == nil {
			if backend, found := liveBackend(snapshot, instance.RouteID); found && len(backend.Jobs) == 1 && backend.Jobs[0].Model == liveModel {
				return backend.Jobs[0].ID
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("long request job was not observed on %s", instance.RouteID)
	return ""
}

func waitLiveRetiredJob(t *testing.T, client *liveClient, instance liveInstance, jobID string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := client.monitor(context.Background())
		if err == nil {
			if backend, found := liveBackend(snapshot, instance.RouteID); found && !backend.Available {
				for _, job := range backend.Jobs {
					if job.ID == jobID {
						t.Logf("Monitor retained unavailable instance %s and request %s", instance.RouteID, jobID)
						return
					}
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("lease retention unverified: Monitor did not retain unavailable instance %s and request %s", instance.RouteID, jobID)
}

func awaitLiveChat(t *testing.T, result <-chan liveChatResult) liveChatResult {
	t.Helper()
	select {
	case response := <-result:
		return response
	case <-time.After(155 * time.Second):
		t.Fatal("long chat request did not finish")
		return liveChatResult{}
	}
}

func requireLiveChatError(t *testing.T, result liveChatResult, status int, kind string) {
	t.Helper()
	if result.Err != nil {
		t.Fatalf("chat failed: %v", result.Err)
	}
	if result.Status != status || result.ErrorType != kind {
		t.Fatalf("chat returned HTTP %d %s, want HTTP %d %s", result.Status, result.ErrorType, status, kind)
	}
}

func TestLiveManagedLifecycle(t *testing.T) {
	base := os.Getenv("DIST_INFER_PAIR_URL")
	admin := os.Getenv("DIST_INFER_ADMIN_TOKEN")
	if base == "" || admin == "" || os.Getenv("DIST_INFER_LIVE_LIFECYCLE") != "1" {
		t.Skip("set DIST_INFER_PAIR_URL, DIST_INFER_ADMIN_TOKEN, and DIST_INFER_LIVE_LIFECYCLE=1 to run the lifecycle test")
	}
	client := newLiveClient(t, base, admin)
	pair := requireLivePair(t, client)
	t.Cleanup(func() { restoreLivePair(t, client, pair) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	target := pair.Instances[0]
	peer := pair.Instances[1]

	var restartTasks [2]liveTask
	for i, instance := range pair.Instances {
		restartTasks[i] = requireLiveAction(t, client, instance, "restart", true)
	}
	for _, instance := range pair.Instances {
		requireLiveDesired(t, client, instance, true)
	}
	waitLiveNoAvailableRoutes(t, client, pair)
	requireLiveChatError(t, client.chat(ctx, "Check temporary availability.", 32, ""), http.StatusServiceUnavailable, "model_unavailable")
	for i, instance := range pair.Instances {
		waitLiveTask(t, client, instance, restartTasks[i].ID)
		waitLiveInstanceState(t, client, instance, true, "running", 200*time.Second)
	}
	waitLiveRoutesAvailable(t, client, pair)
	recovered := requireLiveChatOK(t, client.chat(ctx, "Confirm recovery after restart.", 32, ""))
	completedOn := waitLiveCompletion(t, client, recovered.RequestID)
	if completedOn != target.RouteID && completedOn != peer.RouteID {
		t.Fatalf("recovery request %s completed on unexpected instance %s", recovered.RequestID, completedOn)
	}

	longResult := make(chan liveChatResult, 1)
	go func() {
		longResult <- client.chat(ctx, "Write the integers 1 through 200, one per line, without commentary.", 256, target.RouteID)
	}()
	jobID := waitLiveJob(t, client, target, longResult)
	stopTarget := requireLiveAction(t, client, target, "stop", false)
	waitLiveRetiredJob(t, client, target, jobID)

	peerResult := requireLiveChatOK(t, client.chat(ctx, "Confirm the peer remains available.", 32, ""))
	if instance := waitLiveCompletion(t, client, peerResult.RequestID); instance != peer.RouteID {
		t.Fatalf("peer request %s completed on unexpected instance %s", peerResult.RequestID, instance)
	}

	stoppedRequest := awaitLiveChat(t, longResult)
	if stoppedRequest.Err != nil {
		t.Fatalf("long request failed: %v", stoppedRequest.Err)
	}
	switch stoppedRequest.Status {
	case http.StatusOK:
		stoppedRequest = requireLiveChatOK(t, stoppedRequest)
		if instance := waitLiveCompletion(t, client, stoppedRequest.RequestID); instance != target.RouteID {
			t.Fatalf("long request %s completed on unexpected instance %s", stoppedRequest.RequestID, instance)
		}
	case http.StatusBadGateway:
		requireLiveChatError(t, stoppedRequest, http.StatusBadGateway, "backend_unavailable")
	default:
		t.Fatalf("long request returned HTTP %d %s", stoppedRequest.Status, stoppedRequest.ErrorType)
	}
	waitLiveTask(t, client, target, stopTarget.ID)
	waitLiveInstanceState(t, client, target, false, "stopped", 45*time.Second)
	waitLiveRouteAbsent(t, client, target)

	stopPeer := requireLiveAction(t, client, peer, "stop", false)
	waitLiveTask(t, client, peer, stopPeer.ID)
	waitLiveInstanceState(t, client, peer, false, "stopped", 45*time.Second)
	waitLiveRouteAbsent(t, client, peer)
	requireLiveChatError(t, client.chat(ctx, "Check removed inventory.", 32, ""), http.StatusNotFound, "model_not_found")

	var startTasks [2]liveTask
	for i, instance := range pair.Instances {
		startTasks[i] = requireLiveAction(t, client, instance, "start", false)
	}
	for i, instance := range pair.Instances {
		waitLiveTask(t, client, instance, startTasks[i].ID)
		waitLiveInstanceState(t, client, instance, true, "running", 200*time.Second)
	}
	waitLiveRoutesAvailable(t, client, pair)
	final := requireLiveChatOK(t, client.chat(ctx, "Confirm recovery after start.", 32, ""))
	completedOn = waitLiveCompletion(t, client, final.RequestID)
	if completedOn != target.RouteID && completedOn != peer.RouteID {
		t.Fatalf("final request %s completed on unexpected instance %s", final.RequestID, completedOn)
	}
}
