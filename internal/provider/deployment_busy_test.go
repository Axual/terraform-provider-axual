package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// busyPM is a fake Platform Manager where another action holds the deployment: the next busyFor
// writes answer 409, the deployment is in the state during while it is held (if set), and when the
// hold ends it takes the state heldTo (if set).
type busyPM struct {
	mu      sync.Mutex
	state   string // Stopped, Stopping or Running
	busyFor int
	during  string
	heldTo  string
	actions []string
	deleted bool
}

func (f *busyPM) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/status") {
		rel := map[string]string{"Stopped": "start", "Stopping": "logs", "Running": "stop"}[f.state]
		_ = json.NewEncoder(w).Encode(map[string]any{
			"connectorState": map[string]any{"state": f.state},
			"_links":         map[string]any{rel: map[string]string{"href": "http://pm/" + rel}},
		})
		return
	}
	action := r.Method
	if strings.HasSuffix(r.URL.Path, "/operation") {
		action = r.URL.Query().Get("action")
	}
	f.actions = append(f.actions, action)
	if f.busyFor > 0 {
		f.busyFor--
		if f.during != "" {
			f.state = f.during
		}
		if f.busyFor == 0 && f.heldTo != "" {
			f.state = f.heldTo
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"detail":"Another action on this application deployment is still running. Please try again when it has finished."}`))
		return
	}
	switch action {
	case actionStart:
		f.state = "Running"
	case actionStop:
		f.state = "Stopped"
	case http.MethodDelete:
		if f.state == "Running" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"detail":"Stop the deployment first"}`))
			return
		}
		f.deleted = true
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *busyPM) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.actions...)
}

func newBusyPM(t *testing.T, f *busyPM) *webclient.Client {
	t.Helper()
	for _, d := range []*time.Duration{&busyDelay, &stopRetryDelay, &stopWaitDelay, &startWaitDelay, &statusRetryDelay} {
		t.Cleanup(shorten(d))
	}
	server := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(server.Close)
	return &webclient.Client{HTTPClient: server.Client(), ApiURL: server.URL}
}

// A START keeps trying while another action holds the deployment, also after more 409s than
// startAttempts.
func TestStartWaitsWhileAnotherActionRuns(t *testing.T) {
	fake := &busyPM{state: "Stopped", busyFor: 5}
	client := newBusyPM(t, fake)

	if err := startApplicationDeployment(context.Background(), client, "d1", connectorApplicationType, time.Millisecond); err != nil {
		t.Fatalf("start error = %v, expected none", err)
	}
	if fake.state != "Running" || len(fake.sent()) != 6 {
		t.Errorf("state %s after %v, expected Running after 6 STARTs", fake.state, fake.sent())
	}
}

// When the action that held the deployment was a START (an earlier try whose answer timed out),
// the deployment runs and no START is sent again.
func TestStartIsDoneWhenTheHeldStartRan(t *testing.T) {
	fake := &busyPM{state: "Stopped", busyFor: 2, heldTo: "Running"}
	client := newBusyPM(t, fake)

	if err := startApplicationDeployment(context.Background(), client, "d1", connectorApplicationType, time.Millisecond); err != nil {
		t.Fatalf("start error = %v, expected none", err)
	}
	if !equalActions(fake.sent(), "START", "START") {
		t.Errorf("actions = %v, expected the two STARTs that got 409", fake.sent())
	}
}

// When the action that held the deployment was a STOP, the deployment reports Stopping, with links
// but no start link. That is not a START that went through, so the START is sent again.
func TestStartIsSentAgainWhenTheHeldActionWasAStop(t *testing.T) {
	fake := &busyPM{state: "Stopped", busyFor: 2, during: "Stopping", heldTo: "Stopped"}
	client := newBusyPM(t, fake)

	if err := startApplicationDeployment(context.Background(), client, "d1", connectorApplicationType, time.Millisecond); err != nil {
		t.Fatalf("start error = %v, expected none", err)
	}
	if fake.state != "Running" || !equalActions(fake.sent(), "START", "START", "START") {
		t.Errorf("state %s after %v, expected Running after three STARTs", fake.state, fake.sent())
	}
}

func TestStopWaitsWhileAnotherActionRuns(t *testing.T) {
	fake := &busyPM{state: "Running", busyFor: 5}
	client := newBusyPM(t, fake)

	if err := stopWithRetry(context.Background(), client, "d1", connectorApplicationType); err != nil {
		t.Fatalf("stop error = %v, expected none", err)
	}
	if fake.state != "Stopped" {
		t.Errorf("state = %s, expected Stopped", fake.state)
	}
}

func TestBusyGivesUpAfterTheBudget(t *testing.T) {
	fake := &busyPM{state: "Stopped", busyFor: 1 << 30}
	client := newBusyPM(t, fake)
	saved := busyBudget
	busyBudget = 50 * time.Millisecond
	t.Cleanup(func() { busyBudget = saved })

	err := startApplicationDeployment(context.Background(), client, "d1", connectorApplicationType, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Errorf("start error = %v, expected it to give up because another action was still running", err)
	}
}

// A destroy that started while a START held the deployment: the DELETE gets 409, the START then
// runs the deployment, so the destroy stops it before it deletes it.
func TestDeleteStopsAgainWhenTheHeldStartRan(t *testing.T) {
	fake := &busyPM{state: "Stopped", busyFor: 1, heldTo: "Running"}
	r := &applicationDeploymentResource{provider: AxualProvider{client: newBusyPM(t, fake)}}

	resp := deleteResource(t, r, &ApplicationDeploymentResourceData{
		Id:              types.StringValue("d1"),
		Type:            types.StringValue(connectorApplicationType),
		Configs:         types.MapNull(types.StringType),
		SecretConfigsWo: types.MapNull(types.StringType),
	})
	if resp.Diagnostics.HasError() {
		t.Fatalf("delete error = %v", resp.Diagnostics)
	}
	if !fake.deleted || !equalActions(fake.sent(), "DELETE", "STOP", "DELETE") {
		t.Errorf("deleted = %t after %v, expected DELETE, STOP, DELETE", fake.deleted, fake.sent())
	}
}

func TestIsBusy(t *testing.T) {
	tests := map[string]struct {
		err  error
		busy bool
	}{
		"409":         {&webclient.HTTPError{StatusCode: 409}, true},
		"lock lost":   {&webclient.HTTPError{StatusCode: 403, Body: "ObjectOptimisticLockingFailureException"}, true},
		"504":         {&webclient.HTTPError{StatusCode: 504}, true},
		"500":         {&webclient.HTTPError{StatusCode: 500}, false},
		"400":         {&webclient.HTTPError{StatusCode: 400}, false},
		"timeout":     {timeoutError{}, true},
		"no error":    {nil, false},
		"plain error": {context.Canceled, false},
	}
	for name, test := range tests {
		if got := isBusy(test.err); got != test.busy {
			t.Errorf("%s: isBusy = %t, expected %t", name, got, test.busy)
		}
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "Client.Timeout exceeded" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }
