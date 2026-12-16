package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// fakeConnector is a Platform Manager that knows one Connector deployment. Its live state follows
// ConnectorStateMachine.actionsFor: the `_links` it advertises depend on the state, and START,
// STOP, RESTART and RESET move the state the way Kafka Connect does.
type fakeConnector struct {
	mu         sync.Mutex
	state      string // Undeployed (Undefined on older Platform Manager), Starting, Running, Stopped, Failed
	taskStatus string // "" for no tasks, else Running or Failed
	trace      string
	// startsIn is how many status reads a START stays in Starting before it runs.
	startsIn  int
	failAfter bool // a START ends in Failed instead of Running
	gone      bool // the deployment does not exist
	noReset   bool // a stopped connector is never offered RESET
	noStart   bool // START is never offered, as before the access grant is approved
	// statusFailFrom: from this status read on (1 is the first), every status read answers 403.
	statusFailFrom int
	statusReads    int
	// resetWhenFailed: a failed connector is offered RESET, as on newer Platform Manager versions.
	resetWhenFailed bool
	// recoversIn is how many status reads a Failed connector stays failed before it runs on its own.
	recoversIn int
	actions    []string
	// Like Kafka Connect: STOP leaves a Failed connector Failed.
	stopKeepsFailed bool
	// stopUndeploysFailed: STOP deletes a Failed connector, as Platform Manager does since AXPD-13069.
	stopUndeploysFailed bool
	// stopFails is how many STOPs answer 500; with stopFailsAfterApplying the STOP still happened.
	stopFails              int
	stopFailsAfterApplying bool
	stopFailStatus         int // the status of a failing STOP; 500 when not set
	// busyFor is how many actions answer 409 because another action holds the deployment; when the
	// hold ends the connector takes the state heldTo.
	busyFor int
	heldTo  string
}

func (f *fakeConnector) links() map[string]webclient.Link {
	rels := map[string][]string{
		"Undeployed": {"start"},
		"Undefined":  {"start"},
		"Starting":   {"stop"},
		"Running":    {"stop", "restart"},
		"Failed":     {"stop", "restart"},
		"Stopped":    {"start", "reset"},
	}[f.state]
	if f.state == "Failed" && f.resetWhenFailed {
		rels = append(rels, "reset")
	}
	links := map[string]webclient.Link{}
	for _, rel := range rels {
		if (rel == "reset" && f.noReset) || (rel == "start" && f.noStart) {
			continue
		}
		links[rel] = webclient.Link{Href: "http://pm/" + rel}
	}
	return links
}

func (f *fakeConnector) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/status"):
		f.statusReads++
		if f.statusFailFrom > 0 && f.statusReads >= f.statusFailFrom {
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"detail":"status not readable","status":403}`)
			return
		}
		if f.state == "Starting" {
			if f.startsIn <= 0 {
				f.state = "Running"
				if f.failAfter {
					f.state = "Failed"
				}
			}
			f.startsIn--
		}
		if f.state == "Failed" && f.recoversIn > 0 {
			f.recoversIn--
			if f.recoversIn == 0 {
				f.state, f.trace = "Running", ""
			}
		}
		body := map[string]any{
			"connectorState": map[string]any{"state": f.state, "trace": f.trace},
			"_links":         f.links(),
		}
		if f.taskStatus != "" {
			body["taskStates"] = []map[string]any{{"id": 0, "status": f.taskStatus, "trace": f.trace}}
		}
		_ = json.NewEncoder(w).Encode(body)
	case r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]any{
			"uid":       "dep1",
			"_embedded": map[string]any{"application": map[string]any{"applicationType": "Connector"}},
		})
	case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/task/") && strings.HasSuffix(r.URL.Path, "/restart"):
		f.actions = append(f.actions, "RESTART_TASK")
		f.taskStatus, f.trace = "Running", ""
		w.WriteHeader(http.StatusAccepted)
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/operation"):
		action := r.URL.Query().Get("action")
		f.actions = append(f.actions, action)
		if f.busyFor > 0 {
			if f.busyFor--; f.busyFor == 0 {
				f.state = f.heldTo
			}
			w.WriteHeader(http.StatusConflict)
			_, _ = fmt.Fprint(w, `{"detail":"Another action on this application deployment is still running.","status":409}`)
			return
		}
		if action == "STOP" && f.stopFails > 0 {
			f.stopFails--
			if f.stopFailsAfterApplying {
				f.state = "Stopped"
			}
			status := http.StatusInternalServerError
			if f.stopFailStatus != 0 {
				status = f.stopFailStatus
			}
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, `{"detail":"STOP failed","status":%d}`, status)
			return
		}
		switch action {
		case "START":
			f.state = "Starting"
		case "RESTART":
			// Like Connect: a connector restart leaves a failed task failed.
			f.state = "Running"
		case "STOP":
			switch {
			case f.stopUndeploysFailed && f.state == "Failed":
				f.state = "Undeployed"
			case !(f.stopKeepsFailed && f.state == "Failed"):
				f.state = "Stopped"
			}
		case "RESET":
			f.state = "Undeployed"
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func (f *fakeConnector) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.actions...)
}

// newStateResourceAgainst returns a state resource talking to fake, with every wait shortened.
func newStateResourceAgainst(t *testing.T, fake *fakeConnector) *applicationDeploymentStateResource {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)

	for _, restore := range []func(){
		shorten(&runningWaitDelay), shorten(&resetWaitDelay), shorten(&stopWaitDelay), shorten(&startWaitDelay),
		shorten(&stopRetryDelay),
	} {
		t.Cleanup(restore)
	}
	client := &webclient.Client{HTTPClient: server.Client(), ApiURL: server.URL}
	return &applicationDeploymentStateResource{provider: AxualProvider{client: client}}
}

func shorten(d *time.Duration) func() {
	old := *d
	*d = time.Millisecond
	return func() { *d = old }
}

func equalActions(got []string, want ...string) bool {
	return strings.Join(got, ",") == strings.Join(want, ",")
}

// TestStateResourceRunStartsAnUndeployedConnector runs for `Undeployed` and for `Undefined`, which
// Platform Manager reported for a never-started connector before 17.0.0.
func TestStateResourceRunStartsAnUndeployedConnector(t *testing.T) {
	for _, state := range []string{"Undeployed", "Undefined"} {
		t.Run(state, func(t *testing.T) {
			fake := &fakeConnector{state: state, startsIn: 2}
			r := newStateResourceAgainst(t, fake)

			if _, err := r.run(context.Background(), "dep1", "Connector"); err != nil {
				t.Fatalf("run() error = %v", err)
			}
			if !equalActions(fake.sent(), "START") {
				t.Errorf("actions = %v, expected START", fake.sent())
			}
		})
	}
}

func TestStateResourceRunRestartsAFailedConnector(t *testing.T) {
	fake := &fakeConnector{state: "Failed", trace: "boom"}
	r := newStateResourceAgainst(t, fake)

	if _, err := r.run(context.Background(), "dep1", "Connector"); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if !equalActions(fake.sent(), "RESTART") {
		t.Errorf("actions = %v, expected RESTART", fake.sent())
	}
}

func TestStateResourceRunRestartsAConnectorWithAFailedTask(t *testing.T) {
	fake := &fakeConnector{state: "Running", taskStatus: "Failed", trace: "task died"}
	r := newStateResourceAgainst(t, fake)

	if _, err := r.run(context.Background(), "dep1", "Connector"); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if !equalActions(fake.sent(), "RESTART_TASK") {
		t.Errorf("actions = %v, expected RESTART_TASK", fake.sent())
	}
}

// A failed connector with a failed task needs both: the connector RESTART alone leaves the task failed.
func TestStateResourceRunRestartsAFailedConnectorAndItsFailedTask(t *testing.T) {
	fake := &fakeConnector{state: "Failed", taskStatus: "Failed", trace: "boom"}
	r := newStateResourceAgainst(t, fake)

	if _, err := r.run(context.Background(), "dep1", "Connector"); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if !equalActions(fake.sent(), "RESTART", "RESTART_TASK") {
		t.Errorf("actions = %v, expected RESTART then RESTART_TASK", fake.sent())
	}
}

func TestStateResourceRunLeavesARunningConnectorAlone(t *testing.T) {
	fake := &fakeConnector{state: "Running", taskStatus: "Running"}
	r := newStateResourceAgainst(t, fake)

	if _, err := r.run(context.Background(), "dep1", "Connector"); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if len(fake.sent()) != 0 {
		t.Errorf("actions = %v, expected none", fake.sent())
	}
}

func TestStateResourceRunReportsAConnectorThatFailsAfterStart(t *testing.T) {
	fake := &fakeConnector{state: "Stopped", failAfter: true, trace: "org.apache.kafka.common.errors.TopicAuthorizationException\n\tat ..."}
	r := newStateResourceAgainst(t, fake)

	_, err := r.run(context.Background(), "dep1", "Connector")
	if err == nil {
		t.Fatal("run() error = nil, expected the failure to be reported")
	}
	if !strings.Contains(err.Error(), "TopicAuthorizationException") || strings.Contains(err.Error(), "\tat") {
		t.Errorf("run() error = %q, expected the first line of the trace only", err)
	}
}

// A resumed task can fail once on credentials it read before a rotation, then run with the new ones.
func TestStateResourceRunWaitsOutAShortFailureAfterStart(t *testing.T) {
	fake := &fakeConnector{state: "Stopped", failAfter: true, recoversIn: 2, trace: "Not authorized"}
	r := newStateResourceAgainst(t, fake)

	if _, err := r.run(context.Background(), "dep1", "Connector"); err != nil {
		t.Fatalf("run() error = %v, expected the short failure to be waited out", err)
	}
}

func TestStateResourceRunTimesOutWhenTheConnectorNeverRuns(t *testing.T) {
	old := runningWaitAttempts
	runningWaitAttempts = 3
	t.Cleanup(func() { runningWaitAttempts = old })
	fake := &fakeConnector{state: "Undeployed", startsIn: 100}
	r := newStateResourceAgainst(t, fake)

	_, err := r.run(context.Background(), "dep1", "Connector")
	if err == nil || !strings.Contains(err.Error(), "did not report itself running") {
		t.Fatalf("run() error = %v, expected a timeout", err)
	}
}

func TestStateResourceStopStopsARunningConnector(t *testing.T) {
	fake := &fakeConnector{state: "Running", taskStatus: "Running"}
	r := newStateResourceAgainst(t, fake)

	if _, err := r.stop(context.Background(), "dep1", "Connector"); err != nil {
		t.Fatalf("stop() error = %v", err)
	}
	if !equalActions(fake.sent(), "STOP") {
		t.Errorf("actions = %v, expected STOP", fake.sent())
	}
}

func TestStateResourceStopLeavesAStoppedConnectorAlone(t *testing.T) {
	fake := &fakeConnector{state: "Stopped", taskStatus: "Running"}
	r := newStateResourceAgainst(t, fake)

	if _, err := r.stop(context.Background(), "dep1", "Connector"); err != nil {
		t.Fatalf("stop() error = %v", err)
	}
	if len(fake.sent()) != 0 {
		t.Errorf("actions = %v, expected none", fake.sent())
	}
}

// Destroy must leave the deployment UNDEPLOYED: Platform Manager refuses to delete an active
// Connector principal while it is only STOPPED.
func TestStateResourceDeleteStopsAndResets(t *testing.T) {
	tests := []struct {
		name  string
		state string
		want  []string
	}{
		{name: "running", state: "Running", want: []string{"STOP", "RESET"}},
		{name: "stopped", state: "Stopped", want: []string{"RESET"}},
		{name: "never started", state: "Undeployed", want: nil},
		{name: "never started on older platform manager", state: "Undefined", want: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeConnector{state: test.state, taskStatus: "Running"}
			r := newStateResourceAgainst(t, fake)

			warning, err := r.resetAfterStop(context.Background(), "dep1")
			if err != nil || warning != "" {
				t.Fatalf("delete = (%q, %v), expected no warning and no error", warning, err)
			}
			if !equalActions(fake.sent(), test.want...) {
				t.Errorf("actions = %v, expected %v", fake.sent(), test.want)
			}
		})
	}
}

// A stopped connector that is never offered RESET is a warning the user sees, not only a log line.
func TestStateResourceDeleteWarnsWhenResetIsNotOffered(t *testing.T) {
	old := resetWaitAttempts
	resetWaitAttempts = 3
	t.Cleanup(func() { resetWaitAttempts = old })
	fake := &fakeConnector{state: "Running", taskStatus: "Running", noReset: true}
	r := newStateResourceAgainst(t, fake)

	warning, err := r.resetAfterStop(context.Background(), "dep1")
	if err != nil {
		t.Fatalf("delete error = %v", err)
	}
	if !strings.Contains(warning, "did not offer RESET") {
		t.Errorf("warning = %q, expected it to say RESET was not offered", warning)
	}
	if !equalActions(fake.sent(), "STOP") {
		t.Errorf("actions = %v, expected STOP only", fake.sent())
	}
}

func TestStateResourceApplyRecordsTheLiveStatus(t *testing.T) {
	fake := &fakeConnector{state: "Running", taskStatus: "Running"}
	r := newStateResourceAgainst(t, fake)
	data := applicationDeploymentStateResourceData{
		ApplicationDeployment: types.StringValue("dep1"),
		State:                 types.StringValue(deploymentStateStopped),
	}

	var errs []string
	r.apply(context.Background(), &data, func(summary, detail string) { errs = append(errs, summary+": "+detail) })
	if len(errs) > 0 {
		t.Fatalf("apply() errors = %v", errs)
	}
	if data.CurrentState.ValueString() != "Stopped" {
		t.Errorf("current_state = %q, expected Stopped", data.CurrentState.ValueString())
	}
}

func TestStateResourceApplyReportsAMissingDeployment(t *testing.T) {
	fake := &fakeConnector{gone: true}
	r := newStateResourceAgainst(t, fake)
	data := applicationDeploymentStateResourceData{
		ApplicationDeployment: types.StringValue("dep1"),
		State:                 types.StringValue(deploymentStateRunning),
	}

	var errs []string
	r.apply(context.Background(), &data, func(summary, detail string) { errs = append(errs, summary) })
	if len(errs) != 1 {
		t.Fatalf("apply() errors = %v, expected one", errs)
	}
}

// createState runs Create of r for the desired state, against a fake Platform Manager.
func createState(t *testing.T, r *applicationDeploymentStateResource, state string) resource.CreateResponse {
	t.Helper()
	planned := stateFor(t, r, applicationDeploymentStateResourceData{
		Id:                    types.StringUnknown(),
		ApplicationDeployment: types.StringValue("dep1"),
		State:                 types.StringValue(state),
		CurrentState:          types.StringUnknown(),
	})
	resp := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}}, &resp)
	return resp
}

// A START that is accepted, after which the connector fails, is still saved with the error, so that
// Terraform marks it tainted and destroy stops the deployment.
func TestStateResourceCreateSavesAStartThatFailedAfterwards(t *testing.T) {
	fake := &fakeConnector{state: "Undeployed", failAfter: true, trace: "org.apache.kafka.common.errors.TopicAuthorizationException"}
	r := newStateResourceAgainst(t, fake)

	resp := createState(t, r, deploymentStateRunning)

	if !resp.Diagnostics.HasError() {
		t.Fatal("Create() reported no error, expected the failed start")
	}
	if resp.State.Raw.IsNull() {
		t.Fatal("Create() saved no state, expected the resource so that destroy can stop it")
	}
	var saved applicationDeploymentStateResourceData
	if diags := resp.State.Get(context.Background(), &saved); diags.HasError() {
		t.Fatalf("read saved state: %v", diags)
	}
	if saved.ApplicationDeployment.ValueString() != "dep1" || saved.Id.ValueString() != "dep1" {
		t.Errorf("saved = %+v, expected application_deployment and id dep1", saved)
	}
	if saved.State.ValueString() != deploymentStateRunning || !saved.CurrentState.IsNull() {
		t.Errorf("saved = %+v, expected state RUNNING and no current_state", saved)
	}
	if got := fake.sent(); len(got) == 0 || got[0] != "START" {
		t.Errorf("sent %v, expected a START", got)
	}
}

// A START that is not offered, for example before the access grant is approved, is saved only when
// destroy has something to undo: a stopped connector still offers RESET, a never started one nothing.
func TestStateResourceCreateWhenStartIsNotOffered(t *testing.T) {
	for _, test := range []struct {
		state string
		saved bool
	}{
		{state: "Undeployed", saved: false},
		{state: "Stopped", saved: true},
	} {
		t.Run(test.state, func(t *testing.T) {
			fake := &fakeConnector{state: test.state, noStart: true}
			r := newStateResourceAgainst(t, fake)

			resp := createState(t, r, deploymentStateRunning)

			if !resp.Diagnostics.HasError() {
				t.Fatal("Create() reported no error, expected that START is not offered")
			}
			if saved := !resp.State.Raw.IsNull(); saved != test.saved {
				t.Errorf("Create() saved a state: %t, expected %t", saved, test.saved)
			}
			if got := fake.sent(); len(got) != 0 {
				t.Errorf("sent %v, expected nothing", got)
			}
		})
	}
}

// A status that cannot be read is saved only when an action was sent: a create that sent nothing
// leaves nothing for destroy to undo. A deployment that reached its state is kept, without an error,
// when only the last read fails.
func TestStateResourceCreateWhenTheStatusCannotBeRead(t *testing.T) {
	for _, test := range []struct {
		name      string
		live      string
		desired   string
		failFrom  int
		wantError bool
		wantSaved bool
		wantSent  string
	}{
		{name: "start, status never readable", live: "Undeployed", desired: deploymentStateRunning, failFrom: 1, wantError: true},
		{name: "start accepted, then status lost", live: "Undeployed", desired: deploymentStateRunning, failFrom: 3, wantError: true, wantSaved: true, wantSent: "START"},
		{name: "running, only the last read fails", live: "Running", desired: deploymentStateRunning, failFrom: 2, wantSaved: true},
		{name: "stop, status never readable", live: "Running", desired: deploymentStateStopped, failFrom: 1, wantError: true},
		{name: "stop sent, then status lost", live: "Running", desired: deploymentStateStopped, failFrom: 2, wantError: true, wantSaved: true, wantSent: "STOP"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeConnector{state: test.live, statusFailFrom: test.failFrom}
			r := newStateResourceAgainst(t, fake)

			resp := createState(t, r, test.desired)

			if got := resp.Diagnostics.HasError(); got != test.wantError {
				t.Errorf("Create() error = %t, expected %t: %v", got, test.wantError, resp.Diagnostics)
			}
			if saved := !resp.State.Raw.IsNull(); saved != test.wantSaved {
				t.Errorf("Create() saved a state: %t, expected %t", saved, test.wantSaved)
			} else if saved {
				var data applicationDeploymentStateResourceData
				if diags := resp.State.Get(context.Background(), &data); diags.HasError() {
					t.Fatalf("read saved state: %v", diags)
				}
				if !data.CurrentState.IsNull() {
					t.Errorf("saved current_state = %s, expected none: the status was not readable", data.CurrentState)
				}
			}
			if got := strings.Join(fake.sent(), ","); got != test.wantSent {
				t.Errorf("sent %q, expected %q", got, test.wantSent)
			}
		})
	}
}

func TestRunningWaitBudget(t *testing.T) {
	for deploymentType, attempts := range map[string]int{
		webclient.FlinkSQLApplicationType: flinkRunningWaitAttempts,
		"Connector":                       runningWaitAttempts,
		"Ksml":                            runningWaitAttempts,
	} {
		if got := runningWaitBudget(deploymentType); got != attempts {
			t.Errorf("runningWaitBudget(%q) = %d, expected %d", deploymentType, got, attempts)
		}
	}
}

// Nothing was sent when the deployment cannot be read, so there is nothing to save.
func TestStateResourceCreateSavesNothingWhenTheDeploymentIsMissing(t *testing.T) {
	fake := &fakeConnector{gone: true}
	r := newStateResourceAgainst(t, fake)

	resp := createState(t, r, deploymentStateRunning)

	if !resp.Diagnostics.HasError() {
		t.Fatal("Create() reported no error, expected the missing deployment")
	}
	if !resp.State.Raw.IsNull() {
		t.Error("Create() saved a state for a deployment it could not read")
	}
}

func TestObservedDeploymentState(t *testing.T) {
	tests := []struct {
		name           string
		deploymentType string
		body           string
		expected       string
	}{
		{name: "connector running", deploymentType: "Connector", body: `{"connectorState":{"state":"Running"},"taskStates":[{"id":0,"status":"Running"}]}`, expected: deploymentStateRunning},
		{name: "connector starting", deploymentType: "Connector", body: `{"connectorState":{"state":"Starting"}}`, expected: deploymentStateRunning},
		{name: "connector stopped", deploymentType: "Connector", body: `{"connectorState":{"state":"Stopped"}}`, expected: deploymentStateStopped},
		{name: "connector undeployed", deploymentType: "Connector", body: `{"connectorState":{"state":"Undeployed"}}`, expected: deploymentStateStopped},
		{name: "connector undefined", deploymentType: "Connector", body: `{"connectorState":{"state":"Undefined"}}`, expected: deploymentStateStopped},
		{name: "connector failed", deploymentType: "Connector", body: `{"connectorState":{"state":"Failed"}}`, expected: deploymentStateFailed},
		{name: "connector running with a failed task", deploymentType: "Connector", body: `{"connectorState":{"state":"Running"},"taskStates":[{"id":0,"status":"Running"},{"id":1,"status":"Failed"}]}`, expected: deploymentStateFailed},
		{name: "connector without state", deploymentType: "Connector", body: `{}`, expected: ""},
		{name: "ksml running", deploymentType: "Ksml", body: `{"ksmlStatus":{"status":"Running"}}`, expected: deploymentStateRunning},
		{name: "ksml undeployed", deploymentType: "Ksml", body: `{"ksmlStatus":{"status":"Undeployed"}}`, expected: deploymentStateStopped},
		{name: "ksml failed", deploymentType: "Ksml", body: `{"ksmlStatus":{"status":"Failed"}}`, expected: deploymentStateFailed},
		{name: "flink running", deploymentType: webclient.FlinkSQLApplicationType, body: `{"flinkStatus":{"status":"Running"}}`, expected: deploymentStateRunning},
		{name: "flink failing", deploymentType: webclient.FlinkSQLApplicationType, body: `{"flinkStatus":{"status":"Failing"}}`, expected: deploymentStateFailed},
		{name: "flink cancelled", deploymentType: webclient.FlinkSQLApplicationType, body: `{"flinkStatus":{"status":"Cancelled"}}`, expected: deploymentStateStopped},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var status webclient.ApplicationDeploymentStatusResponse
			if err := json.Unmarshal([]byte(test.body), &status); err != nil {
				t.Fatal(err)
			}
			if got := observedDeploymentState(test.deploymentType, &status); got != test.expected {
				t.Errorf("observedDeploymentState() = %q, expected %q", got, test.expected)
			}
		})
	}
}

func TestLiveDeploymentStatus(t *testing.T) {
	status := webclient.ApplicationDeploymentStatusResponse{}
	status.ConnectorState.State = "Running"
	status.KsmlStatus.Status = "Undeployed"
	status.FlinkStatus.Status = "Failed"
	for deploymentType, expected := range map[string]string{
		"Connector":                       "Running",
		"Ksml":                            "Undeployed",
		webclient.FlinkSQLApplicationType: "Failed",
	} {
		if got := liveDeploymentStatus(deploymentType, &status); got != expected {
			t.Errorf("liveDeploymentStatus(%s) = %q, expected %q", deploymentType, got, expected)
		}
	}
}

func TestFailureTrace(t *testing.T) {
	status := webclient.ApplicationDeploymentStatusResponse{}
	if got := failureTrace(&status); got != "" {
		t.Errorf("failureTrace() = %q, expected empty", got)
	}
	if err := json.Unmarshal([]byte(`{"taskStates":[{"id":0,"status":"Failed","trace":"first line\nsecond line"}]}`), &status); err != nil {
		t.Fatal(err)
	}
	if got := failureTrace(&status); got != ": first line" {
		t.Errorf("failureTrace() = %q, expected the task's first trace line", got)
	}
}

func TestIsAutostart(t *testing.T) {
	for _, test := range []struct {
		value    types.Bool
		expected bool
	}{
		{types.BoolNull(), true},
		{types.BoolUnknown(), true},
		{types.BoolValue(true), true},
		{types.BoolValue(false), false},
	} {
		if got := isAutostart(test.value); got != test.expected {
			t.Errorf("isAutostart(%v) = %t, expected %t", test.value, got, test.expected)
		}
	}
}

func TestIsOnlyAutostartChange(t *testing.T) {
	configs := func(value string) types.Map {
		return types.MapValueMust(types.StringType, map[string]attr.Value{"topics": types.StringValue(value)})
	}
	base := func() ApplicationDeploymentResourceData {
		return ApplicationDeploymentResourceData{
			Configs:           configs("a"),
			Definition:        types.StringNull(),
			DeploymentSize:    types.StringNull(),
			RestartPolicy:     types.StringNull(),
			TargetId:          types.StringValue("cluster"),
			TargetVersion:     types.StringValue("1.0.0"),
			SqlScript:         types.StringNull(),
			GenerateTablesSql: types.BoolNull(),
			Autostart:         types.BoolValue(true),
			SecretConfigKeys:  types.SetValueMust(types.StringType, nil),
		}
	}

	tests := []struct {
		name     string
		change   func(plan *ApplicationDeploymentResourceData)
		expected bool
	}{
		{name: "only autostart", change: func(p *ApplicationDeploymentResourceData) { p.Autostart = types.BoolValue(false) }, expected: true},
		{name: "configs", change: func(p *ApplicationDeploymentResourceData) { p.Configs = configs("b") }, expected: false},
		{name: "target", change: func(p *ApplicationDeploymentResourceData) { p.TargetId = types.StringValue("other") }, expected: false},
		{name: "target version", change: func(p *ApplicationDeploymentResourceData) { p.TargetVersion = types.StringValue("2.0.0") }, expected: false},
		{name: "unknown target", change: func(p *ApplicationDeploymentResourceData) { p.TargetId = types.StringUnknown() }, expected: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			state, plan := base(), base()
			test.change(&plan)
			if got := isOnlyAutostartChange(&state, &plan); got != test.expected {
				t.Errorf("isOnlyAutostartChange() = %t, expected %t", got, test.expected)
			}
		})
	}
}

func TestMapLiveStatus(t *testing.T) {
	for live, expected := range map[string]string{
		"": "", "Running": deploymentStateRunning, "STARTING": deploymentStateRunning,
		"Stopped": deploymentStateStopped, "Undefined": deploymentStateStopped, "Undeployed": deploymentStateStopped,
		"Failed": deploymentStateFailed, "Failing": deploymentStateFailed,
	} {
		if got := mapLiveStatus(live); got != expected {
			t.Errorf("mapLiveStatus(%q) = %q, expected %q", live, got, expected)
		}
	}
}

// A Failed connector gets a warning at once, and no RESET is sent.
func TestStateResourceDeleteWarnsAtOnceForAFailedConnector(t *testing.T) {
	fake := &fakeConnector{state: "Failed", taskStatus: "Failed", stopKeepsFailed: true}
	r := newStateResourceAgainst(t, fake)

	warning, err := r.resetAfterStop(context.Background(), "dep1")
	if err != nil {
		t.Fatalf("delete error = %v", err)
	}
	if !strings.Contains(warning, "its connector is Failed") || !strings.Contains(warning, "Restart the connector") {
		t.Errorf("warning = %q, expected it to say the connector is Failed and how to fix it", warning)
	}
	if !equalActions(fake.sent(), "STOP") {
		t.Errorf("actions = %v, expected STOP only, no RESET", fake.sent())
	}
}

// Platform Manager with AXPD-13069 deletes a Failed connector on STOP: apply and destroy end without a warning.
func TestStateResourceStopOfAFailedConnectorThatIsDeleted(t *testing.T) {
	fake := &fakeConnector{state: "Failed", taskStatus: "Failed", stopUndeploysFailed: true}
	r := newStateResourceAgainst(t, fake)
	data := applicationDeploymentStateResourceData{
		ApplicationDeployment: types.StringValue("dep1"),
		State:                 types.StringValue(deploymentStateStopped),
	}

	var errs []string
	r.apply(context.Background(), &data, func(summary, detail string) { errs = append(errs, summary+": "+detail) })
	if len(errs) > 0 || data.CurrentState.ValueString() != "Undeployed" {
		t.Fatalf("apply() errors = %v, current_state = %q, expected no error and Undeployed", errs, data.CurrentState.ValueString())
	}

	fake.state, fake.actions = "Failed", nil
	warning, err := r.resetAfterStop(context.Background(), "dep1")
	if err != nil || warning != "" {
		t.Fatalf("delete = (%q, %v), expected no warning and no error", warning, err)
	}
	if !equalActions(fake.sent(), "STOP") {
		t.Errorf("actions = %v, expected STOP only", fake.sent())
	}
}

// A destroy while another START holds the connector waits for it, then stops and resets it.
func TestStateResourceDeleteWaitsWhileAnotherActionRuns(t *testing.T) {
	fake := &fakeConnector{state: "Stopped", busyFor: 2, heldTo: "Running"}
	r := newStateResourceAgainst(t, fake)
	t.Cleanup(shorten(&busyDelay))

	warning, err := r.resetAfterStop(context.Background(), "dep1")
	if err != nil || warning != "" {
		t.Fatalf("delete error = %v, warning = %q, expected neither", err, warning)
	}
	if !equalActions(fake.sent(), "RESET", "RESET", "STOP", "RESET") || fake.state != "Undeployed" {
		t.Errorf("actions = %v, state %s, expected RESET, RESET, STOP, RESET and Undeployed", fake.sent(), fake.state)
	}
}

// A STOP that fails (a 500 during a worker rebalance) is retried, like START.
func TestStopIsRetried(t *testing.T) {
	fake := &fakeConnector{state: "Running", taskStatus: "Running", stopFails: 2}
	r := newStateResourceAgainst(t, fake)

	if _, err := stopDeploymentAndWait(context.Background(), r.provider.client, "dep1", connectorApplicationType); err != nil {
		t.Fatalf("stop error = %v", err)
	}
	if !equalActions(fake.sent(), "STOP", "STOP", "STOP") {
		t.Errorf("actions = %v, expected three STOPs", fake.sent())
	}
}

// A STOP that went through although its answer was an error is not sent again.
func TestStopIsNotSentTwiceWhenItWentThrough(t *testing.T) {
	fake := &fakeConnector{state: "Running", taskStatus: "Running", stopFails: 1, stopFailsAfterApplying: true}
	r := newStateResourceAgainst(t, fake)

	if _, err := stopDeploymentAndWait(context.Background(), r.provider.client, "dep1", connectorApplicationType); err != nil {
		t.Fatalf("stop error = %v", err)
	}
	if !equalActions(fake.sent(), "STOP") {
		t.Errorf("actions = %v, expected one STOP", fake.sent())
	}
}

func TestStopGivesUpAfterTheLastAttempt(t *testing.T) {
	fake := &fakeConnector{state: "Running", taskStatus: "Running", stopFails: 10}
	r := newStateResourceAgainst(t, fake)

	_, err := stopDeploymentAndWait(context.Background(), r.provider.client, "dep1", connectorApplicationType)
	if err == nil || !strings.Contains(err.Error(), "after 3 attempts") {
		t.Fatalf("stop error = %v, expected it to give up after 3 attempts", err)
	}
	if len(fake.sent()) != 3 {
		t.Errorf("actions = %v, expected three STOPs", fake.sent())
	}
}

// A newer Platform Manager offers RESET for a failed connector: it is sent at once, with no warning.
func TestStateResourceDeleteResetsAFailedConnectorWhenResetIsOffered(t *testing.T) {
	fake := &fakeConnector{state: "Failed", taskStatus: "Failed", stopKeepsFailed: true, resetWhenFailed: true}
	r := newStateResourceAgainst(t, fake)

	warning, err := r.resetAfterStop(context.Background(), "dep1")
	if err != nil || warning != "" {
		t.Fatalf("delete = (%q, %v), expected no warning and no error", warning, err)
	}
	if !equalActions(fake.sent(), "STOP", "RESET") {
		t.Errorf("actions = %v, expected STOP and RESET", fake.sent())
	}
}

// A 4xx will not get better, so STOP is not retried.
func TestStopIsNotRetriedForAClientError(t *testing.T) {
	fake := &fakeConnector{state: "Running", taskStatus: "Running", stopFails: 10, stopFailStatus: http.StatusBadRequest}
	r := newStateResourceAgainst(t, fake)

	_, err := stopDeploymentAndWait(context.Background(), r.provider.client, "dep1", connectorApplicationType)
	if err == nil || strings.Contains(err.Error(), "after 3 attempts") {
		t.Fatalf("stop error = %v, expected the 400 at once", err)
	}
	if len(fake.sent()) != 1 {
		t.Errorf("actions = %v, expected one STOP", fake.sent())
	}
}
