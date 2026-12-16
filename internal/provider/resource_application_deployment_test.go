package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestShouldStopDeployment asserts that the decision to stop a deployment follows the `stop`
// link advertised by GET /application_deployments/{uid}/status. The fixtures are real API
// responses for the three application types, in a not-running and a running state.
func TestShouldStopDeployment(t *testing.T) {
	tests := []struct {
		name           string
		deploymentType string
		fixture        string
		expected       bool
	}{
		{name: "connector not running", deploymentType: "Connector", fixture: "deployment_status_connector_stopped.json", expected: false},
		{name: "connector undeployed", deploymentType: "Connector", fixture: "deployment_status_connector_undeployed.json", expected: false},
		{name: "connector undeployed but still deployed", deploymentType: "Connector", fixture: "deployment_status_connector_undeployed_stop.json", expected: true},
		{name: "connector running", deploymentType: "Connector", fixture: "deployment_status_connector_running.json", expected: true},
		{name: "flink undeployed", deploymentType: webclient.FlinkSQLApplicationType, fixture: "deployment_status_flink_undeployed.json", expected: false},
		{name: "flink stopped", deploymentType: webclient.FlinkSQLApplicationType, fixture: "deployment_status_flink_stopped.json", expected: false},
		{name: "flink starting", deploymentType: webclient.FlinkSQLApplicationType, fixture: "deployment_status_flink_starting.json", expected: true},
		{name: "ksml undeployed", deploymentType: "Ksml", fixture: "deployment_status_ksml_stopped.json", expected: false},
		{name: "ksml starting", deploymentType: "Ksml", fixture: "deployment_status_ksml_starting.json", expected: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status := readStatusFixture(t, test.fixture)
			if got := shouldStopDeployment(test.deploymentType, status); got != test.expected {
				t.Errorf("shouldStopDeployment() = %t, expected %t", got, test.expected)
			}
		})
	}
}

// TestShouldStopDeploymentWithoutLinks covers responses that carry no usable `_links`. No rels does
// not mean "already stopped" - a missing APPLICATION_DEPLOYMENT_UPDATE permission, an unavailable
// provisioner and an unknown Ververica state all report none - so the reported status decides.
func TestShouldStopDeploymentWithoutLinks(t *testing.T) {
	tests := []struct {
		name           string
		deploymentType string
		body           string
		expected       bool
	}{
		{name: "no links at all", deploymentType: "Connector", body: `{}`, expected: false},
		{name: "empty links", deploymentType: "Connector", body: `{"_links":{}}`, expected: false},
		{name: "connector running", deploymentType: "Connector", body: `{"connectorState":{"state":"Running"}}`, expected: true},
		{name: "connector undeployed", deploymentType: "Connector", body: `{"connectorState":{"state":"Undeployed"}}`, expected: false},
		{name: "connector undefined", deploymentType: "Connector", body: `{"connectorState":{"state":"Undefined"}}`, expected: false},
		{name: "ksml running", deploymentType: "Ksml", body: `{"ksmlStatus":{"status":"Running"}}`, expected: true},
		{name: "ksml undeployed", deploymentType: "Ksml", body: `{"ksmlStatus":{"status":"Undeployed"}}`, expected: false},
		{name: "flink running", deploymentType: webclient.FlinkSQLApplicationType, body: `{"flinkStatus":{"status":"Running"}}`, expected: true},
		{name: "flink undeployed", deploymentType: webclient.FlinkSQLApplicationType, body: `{"flinkStatus":{"status":"Undeployed"}}`, expected: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var status webclient.ApplicationDeploymentStatusResponse
			if err := json.Unmarshal([]byte(test.body), &status); err != nil {
				t.Fatalf("unable to unmarshal %s: %s", test.body, err)
			}
			if got := shouldStopDeployment(test.deploymentType, &status); got != test.expected {
				t.Errorf("shouldStopDeployment() = %t for %s, expected %t", got, test.body, test.expected)
			}
		})
	}
}

// TestIsDeploymentStopped pins the states each application type is allowed to be deleted from. The
// values are the ones the API reports: KSML never says `Stopped` (a stopped app is `Undeployed`),
// and a Connector that is not on Connect says `Undeployed` (`Undefined` on older Platform Manager).
func TestIsDeploymentStopped(t *testing.T) {
	tests := []struct {
		name           string
		deploymentType string
		status         string
		expected       bool
	}{
		{name: "connector stopped", deploymentType: "Connector", status: "Stopped", expected: true},
		{name: "connector undeployed", deploymentType: "Connector", status: "Undeployed", expected: true},
		{name: "connector never ran on older platform manager", deploymentType: "Connector", status: "Undefined", expected: true},
		{name: "connector failed", deploymentType: "Connector", status: "Failed", expected: true},
		{name: "connector running", deploymentType: "Connector", status: "Running", expected: false},
		{name: "connector starting", deploymentType: "Connector", status: "Starting", expected: false},
		{name: "ksml undeployed", deploymentType: "Ksml", status: "Undeployed", expected: true},
		{name: "ksml failed", deploymentType: "Ksml", status: "Failed", expected: true},
		{name: "ksml completed", deploymentType: "Ksml", status: "Completed", expected: true},
		{name: "ksml running", deploymentType: "Ksml", status: "Running", expected: false},
		{name: "ksml starting", deploymentType: "Ksml", status: "Starting", expected: false},
		{name: "flink stopped", deploymentType: webclient.FlinkSQLApplicationType, status: "Stopped", expected: true},
		{name: "flink stopping", deploymentType: webclient.FlinkSQLApplicationType, status: "Stopping", expected: false},
		{name: "flink undeployed", deploymentType: webclient.FlinkSQLApplicationType, status: "Undeployed", expected: true},
		{name: "flink failed", deploymentType: webclient.FlinkSQLApplicationType, status: "Failed", expected: true},
		{name: "flink running", deploymentType: webclient.FlinkSQLApplicationType, status: "Running", expected: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status := statusOf(test.deploymentType, test.status)
			if got := isDeploymentStopped(test.deploymentType, status); got != test.expected {
				t.Errorf("isDeploymentStopped(%s, %s) = %t, expected %t", test.deploymentType, test.status, got, test.expected)
			}
		})
	}
}

// TestIsDeploymentRunning covers the other half of the pair: only `Running` counts as running, for
// every application type.
func TestIsDeploymentRunning(t *testing.T) {
	for _, deploymentType := range []string{"Connector", "Ksml", webclient.FlinkSQLApplicationType} {
		for _, test := range []struct {
			status   string
			expected bool
		}{
			{status: "Running", expected: true},
			{status: "Starting", expected: false},
			{status: "Failed", expected: false},
			{status: "", expected: false},
		} {
			t.Run(deploymentType+" "+test.status, func(t *testing.T) {
				status := statusOf(deploymentType, test.status)
				if got := isDeploymentRunning(deploymentType, status); got != test.expected {
					t.Errorf("isDeploymentRunning(%s, %q) = %t, expected %t", deploymentType, test.status, got, test.expected)
				}
			})
		}
	}
}

// statusOf builds a status response that reports `status` on the field belonging to the type.
func statusOf(deploymentType string, status string) *webclient.ApplicationDeploymentStatusResponse {
	response := &webclient.ApplicationDeploymentStatusResponse{}
	switch {
	case isFlinkSQL(deploymentType):
		response.FlinkStatus.Status = status
	case isKSML(deploymentType):
		response.KsmlStatus.Status = status
	default:
		response.ConnectorState.State = status
	}
	return response
}

func readStatusFixture(t *testing.T, name string) *webclient.ApplicationDeploymentStatusResponse {
	t.Helper()

	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("unable to read fixture %s: %s", name, err)
	}

	var status webclient.ApplicationDeploymentStatusResponse
	if err := json.Unmarshal(body, &status); err != nil {
		t.Fatalf("unable to unmarshal fixture %s: %s", name, err)
	}
	return &status
}

// TestIsFlinkTaskSizeOnlyChange covers which updates take the API's `flink_task_size`-only patch
// path: only a FLINK_SQL deployment whose size is the single difference between state and plan.
func TestIsFlinkTaskSizeOnlyChange(t *testing.T) {
	flinkState := func() ApplicationDeploymentResourceData {
		return ApplicationDeploymentResourceData{
			Type:              types.StringValue("FLINK_SQL"),
			DeploymentSize:    types.StringValue("S"),
			SqlScript:         types.StringValue("INSERT INTO out SELECT * FROM in;"),
			GenerateTablesSql: types.BoolValue(true),
		}
	}

	tests := []struct {
		name     string
		state    func(*ApplicationDeploymentResourceData)
		plan     func(*ApplicationDeploymentResourceData)
		expected bool
	}{
		{
			name:     "size only",
			plan:     func(d *ApplicationDeploymentResourceData) { d.DeploymentSize = types.StringValue("M") },
			expected: true,
		},
		{
			name:     "nothing changed",
			plan:     func(d *ApplicationDeploymentResourceData) {},
			expected: false,
		},
		{
			name: "size and sql",
			plan: func(d *ApplicationDeploymentResourceData) {
				d.DeploymentSize = types.StringValue("M")
				d.SqlScript = types.StringValue("INSERT INTO out SELECT `key` FROM in;")
			},
			expected: false,
		},
		{
			name: "size and generate_tables_sql",
			plan: func(d *ApplicationDeploymentResourceData) {
				d.DeploymentSize = types.StringValue("M")
				d.GenerateTablesSql = types.BoolValue(false)
			},
			expected: false,
		},
		{
			name: "unknown size",
			plan: func(d *ApplicationDeploymentResourceData) {
				d.DeploymentSize = types.StringUnknown()
			},
			expected: false,
		},
		{
			name:  "ksml size change",
			state: func(d *ApplicationDeploymentResourceData) { d.Type = types.StringValue("Ksml") },
			plan: func(d *ApplicationDeploymentResourceData) {
				d.Type = types.StringValue("Ksml")
				d.DeploymentSize = types.StringValue("M")
			},
			expected: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			state := flinkState()
			if test.state != nil {
				test.state(&state)
			}
			plan := flinkState()
			test.plan(&plan)

			if got := isFlinkTaskSizeOnlyChange(&state, &plan); got != test.expected {
				t.Errorf("isFlinkTaskSizeOnlyChange() = %t, expected %t", got, test.expected)
			}
		})
	}
}

// TestStopWaitBudget asserts that a FLINK_SQL deployment gets the long Ververica budget and every
// other type the short one.
func TestStopWaitBudget(t *testing.T) {
	tests := []struct {
		name           string
		deploymentType string
		attempts       int
		delay          time.Duration
	}{
		{name: "flink", deploymentType: webclient.FlinkSQLApplicationType, attempts: flinkStopWaitAttempts, delay: flinkStopWaitDelay},
		{name: "connector", deploymentType: "Connector", attempts: stopWaitAttempts, delay: stopWaitDelay},
		{name: "ksml", deploymentType: "Ksml", attempts: stopWaitAttempts, delay: stopWaitDelay},
		{name: "empty", deploymentType: "", attempts: stopWaitAttempts, delay: stopWaitDelay},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			attempts, delay := stopWaitBudget(test.deploymentType)
			if attempts != test.attempts || delay != test.delay {
				t.Errorf("stopWaitBudget(%q) = (%d, %s), expected (%d, %s)", test.deploymentType, attempts, delay, test.attempts, test.delay)
			}
		})
	}
}

// TestDeleteWithRetry asserts that only a FLINK_SQL delete is retried, and that every other type's
// error reaches the caller unwrapped, exactly as the client returned it.
func TestDeleteWithRetry(t *testing.T) {
	apiErr := errors.New("403 Forbidden")

	t.Run("connector failure is not retried or wrapped", func(t *testing.T) {
		calls := 0
		err := deleteWithRetry(context.Background(), "Connector", 0, func() error {
			calls++
			return apiErr
		})
		if calls != 1 {
			t.Errorf("delete called %d times, expected 1", calls)
		}
		if !errors.Is(err, apiErr) || err.Error() != apiErr.Error() {
			t.Errorf("error = %v, expected the original %v", err, apiErr)
		}
	})

	t.Run("flink failure is retried", func(t *testing.T) {
		calls := 0
		err := deleteWithRetry(context.Background(), webclient.FlinkSQLApplicationType, 0, func() error {
			calls++
			return apiErr
		})
		if calls != flinkDeleteAttempts {
			t.Errorf("delete called %d times, expected %d", calls, flinkDeleteAttempts)
		}
		if err == nil {
			t.Error("expected an error after all attempts failed")
		}
	})

	t.Run("flink succeeds on a later attempt", func(t *testing.T) {
		calls := 0
		err := deleteWithRetry(context.Background(), webclient.FlinkSQLApplicationType, 0, func() error {
			calls++
			if calls < 3 {
				return apiErr
			}
			return nil
		})
		if err != nil || calls != 3 {
			t.Errorf("got (%v, %d calls), expected (nil, 3 calls)", err, calls)
		}
	})
}

// TestIsKafkaConnectTarget: only a Connector on a registered Kafka Connect cluster counts. Legacy
// Axual Connect and FLINK_SQL, which also sets target_id, keep working with autostart = true.
func TestIsKafkaConnectTarget(t *testing.T) {
	tests := []struct {
		name     string
		appType  string
		targetId types.String
		want     bool
	}{
		{"connector on a Kafka Connect cluster", "Connector", types.StringValue("cc00000000000000000000000jsonlog"), true},
		{"connector with no target", "Connector", types.StringNull(), false},
		{"connector with an empty target", "Connector", types.StringValue(""), false},
		{"connector on legacy Axual Connect", "Connector", types.StringValue("axualconnect-dta"), false},
		{"connector with an unknown target", "Connector", types.StringUnknown(), false},
		{"flink sql on a flink cluster", webclient.FlinkSQLApplicationType, types.StringValue("f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1"), false},
		{"ksml", "Ksml", types.StringValue("anything"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := ApplicationDeploymentResourceData{Type: types.StringValue(tt.appType), TargetId: tt.targetId}
			if got := isKafkaConnectTarget(&data); got != tt.want {
				t.Errorf("isKafkaConnectTarget() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestIsConnectTargetChange: no target and the synthesized `axualconnect-` target are the same
// runtime, so only a move to or between Kafka Connect clusters counts.
func TestIsConnectTargetChange(t *testing.T) {
	tests := []struct {
		name        string
		state, plan types.String
		want        bool
	}{
		{"axual connect to kafka connect", types.StringValue("axualconnect-dta"), types.StringValue("cc1"), true},
		{"kafka connect to axual connect", types.StringValue("cc1"), types.StringNull(), true},
		{"kafka connect to another", types.StringValue("cc1"), types.StringValue("cc2"), true},
		{"same kafka connect cluster", types.StringValue("cc1"), types.StringValue("cc1"), false},
		{"null to synthesized axual connect", types.StringNull(), types.StringValue("axualconnect-dta"), false},
		{"unknown plan", types.StringValue("cc1"), types.StringUnknown(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isConnectTargetChange(tt.state, tt.plan); got != tt.want {
				t.Errorf("isConnectTargetChange() = %v, want %v", got, tt.want)
			}
		})
	}
}

// A KSML deployment is created on the KSML runtime named by `target_id`. Without it the key is left out.
func TestCreateRequestSendsTheTargetOfAKsmlDeployment(t *testing.T) {
	tests := map[string]struct {
		target     types.String
		wantTarget any
	}{
		"target set": {types.StringValue("ksml-runtime"), "ksml-runtime"},
		"no target":  {types.StringNull(), nil},
		"unknown":    {types.StringUnknown(), nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			data := ApplicationDeploymentResourceData{
				Type:          types.StringValue("Ksml"),
				Application:   types.StringValue("a1"),
				Environment:   types.StringValue("e1"),
				Definition:    types.StringValue("streams: {}"),
				TargetId:      tt.target,
				TargetVersion: types.StringNull(),
			}

			request, err := createApplicationDeploymentRequestFromData(context.Background(), &data, nil)
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatal(err)
			}

			if fields["targetId"] != tt.wantTarget {
				t.Errorf("targetId = %v, want %v (body %s)", fields["targetId"], tt.wantTarget, body)
			}
			if configs, _ := fields["configs"].(map[string]any); configs["ksml_definition"] != "streams: {}" {
				t.Errorf("configs = %v, want the KSML definition (body %s)", fields["configs"], body)
			}
		})
	}
}

// TestUpdateRequestSendsTargetOnlyWhenItChanges guards Platform Manager 15.0.x, which refuses a
// PATCH body that contains `targetId` or `targetVersion`.
func TestUpdateRequestSendsTargetOnlyWhenItChanges(t *testing.T) {
	deployment := func(appType, targetId, targetVersion string) ApplicationDeploymentResourceData {
		data := ApplicationDeploymentResourceData{
			Type:           types.StringValue(appType),
			DeploymentSize: types.StringValue("M"),
			TargetId:       types.StringNull(),
			TargetVersion:  types.StringNull(),
		}
		if targetId != "" {
			data.TargetId = types.StringValue(targetId)
		}
		if targetVersion != "" {
			data.TargetVersion = types.StringValue(targetVersion)
		}
		return data
	}
	tests := []struct {
		name        string
		state, plan ApplicationDeploymentResourceData
		wantTarget  bool
		wantClear   bool
	}{
		{name: "KSML, target unchanged", state: deployment("Ksml", "ksml-target", ""), plan: deployment("Ksml", "ksml-target", ""), wantTarget: false},
		{name: "KSML, target changed", state: deployment("Ksml", "ksml-target", ""), plan: deployment("Ksml", "other-target", ""), wantTarget: true},
		{name: "Connector, target unchanged", state: deployment("Connector", "kc-cluster", "1.0.0"), plan: deployment("Connector", "kc-cluster", "1.0.0"), wantTarget: false},
		{name: "Connector, only version changed", state: deployment("Connector", "kc-cluster", "1.0.0"), plan: deployment("Connector", "kc-cluster", "2.0.0"), wantTarget: true},
		{name: "Connector, new target", state: deployment("Connector", "", ""), plan: deployment("Connector", "kc-cluster", "1.0.0"), wantTarget: true},
		{name: "FLINK_SQL, target changed", state: deployment(webclient.FlinkSQLApplicationType, "flink-a", ""), plan: deployment(webclient.FlinkSQLApplicationType, "flink-b", ""), wantTarget: false},
		// target_version keeps its old value in the plan (UseStateForUnknown); ClearTarget sends both as null.
		{name: "Connector, moved to Axual Connect", state: deployment("Connector", "kc-cluster", "1.0.0"), plan: deployment("Connector", "axualconnect-dta", "1.0.0"), wantClear: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err := createApplicationUpdateDeploymentRequestFromData(context.Background(), &tt.plan, &tt.state, nil)
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatal(err)
			}
			targetId, hasTarget := fields["targetId"]
			targetVersion, hasVersion := fields["targetVersion"]
			if request.ClearTarget != tt.wantClear {
				t.Errorf("ClearTarget = %v, want %v", request.ClearTarget, tt.wantClear)
			}
			if tt.wantClear {
				if !hasTarget || targetId != nil || !hasVersion || targetVersion != nil {
					t.Errorf("want targetId and targetVersion sent as null (body %s)", body)
				}
				return
			}
			if hasTarget != tt.wantTarget {
				t.Errorf("targetId sent = %v, want %v (body %s)", hasTarget, tt.wantTarget, body)
			}
			if !tt.wantTarget && hasVersion {
				t.Errorf("targetVersion sent, want none (body %s)", body)
			}
			if tt.wantTarget && !tt.plan.TargetVersion.IsNull() {
				if fields["targetVersion"] != tt.plan.TargetVersion.ValueString() {
					t.Errorf("targetVersion = %v, want %s (body %s)", fields["targetVersion"], tt.plan.TargetVersion.ValueString(), body)
				}
			}
		})
	}
}

// A plan that leaves out configs, a definition or a SQL script of a deployment that has one is
// refused, unless the deployment is replaced: a replace creates a new deployment and clears nothing.
func TestRefuseClearingDeployment(t *testing.T) {
	configs := types.MapValueMust(types.StringType, map[string]attr.Value{"topic": types.StringValue("orders")})
	state := ApplicationDeploymentResourceData{
		Application: types.StringValue("app1"), Environment: types.StringValue("env1"), Type: types.StringValue("Connector"),
		Configs: configs, Definition: types.StringNull(), SqlScript: types.StringNull(), TargetId: types.StringValue("t1"),
	}
	tests := []struct {
		name    string
		change  func(*ApplicationDeploymentResourceData)
		wantErr string
	}{
		{"configs kept", func(*ApplicationDeploymentResourceData) {}, ""},
		{"configs left out", func(p *ApplicationDeploymentResourceData) { p.Configs = types.MapNull(types.StringType) }, "Missing configs"},
		{"other application (replace)", func(p *ApplicationDeploymentResourceData) {
			p.Configs, p.Application = types.MapNull(types.StringType), types.StringValue("app2")
		}, ""},
		{"application not known yet (replace)", func(p *ApplicationDeploymentResourceData) {
			p.Configs, p.Application = types.MapNull(types.StringType), types.StringUnknown()
		}, ""},
		{"other environment (replace)", func(p *ApplicationDeploymentResourceData) {
			p.Configs, p.Environment = types.MapNull(types.StringType), types.StringValue("env2")
		}, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := state
			test.change(&plan)
			var diags diag.Diagnostics
			if !deploymentIsReplaced(&plan, &state) {
				refuseClearingDeployment(&plan, &state, &diags)
			}
			got := ""
			if diags.HasError() {
				got = diags.Errors()[0].Summary()
			}
			if got != test.wantErr {
				t.Errorf("error = %q, expected %q", got, test.wantErr)
			}
		})
	}

	flink := ApplicationDeploymentResourceData{
		Application: types.StringValue("app1"), Environment: types.StringValue("env1"), Type: types.StringValue("FLINK_SQL"),
		Configs: types.MapNull(types.StringType), SqlScript: types.StringValue("INSERT INTO a SELECT * FROM b"), TargetId: types.StringValue("f1"),
	}
	plan := flink
	plan.SqlScript, plan.TargetId = types.StringNull(), types.StringValue("f2")
	if !deploymentIsReplaced(&plan, &flink) {
		t.Error("another target of a FLINK_SQL deployment replaces it")
	}

	ksml := ApplicationDeploymentResourceData{
		Application: types.StringValue("app1"), Environment: types.StringValue("env1"), Type: types.StringValue("Ksml"),
		Configs: types.MapNull(types.StringType), Definition: types.StringValue("pipelines: {}"), TargetId: types.StringValue("k1"),
	}
	plan = ksml
	plan.TargetId = types.StringValue("k2")
	if !deploymentIsReplaced(&plan, &ksml) {
		t.Error("another target of a KSML deployment replaces it")
	}
}

// An imported deployment on a Kafka Connect cluster gets autostart = false, the only value allowed
// there; one on Axual Connect keeps the default true.
func TestDeploymentImportSetsAutostart(t *testing.T) {
	for target, want := range map[string]bool{"cc00000000000000000000000jsonlog": false, "axualconnect-alpha": true} {
		t.Run(target, func(t *testing.T) {
			client := fakePM(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"uid":"dep1","targetId":"` + target + `","configs":[{"configKey":"topic","configValue":"orders"}],` +
					`"_embedded":{"application":{"uid":"app1","applicationType":"Connector"},"environment":{"uid":"env1"}}}`))
			})
			r := &applicationDeploymentResource{provider: AxualProvider{client: client}}
			resp := resource.ImportStateResponse{State: emptyState(t, r)}
			r.ImportState(context.Background(), resource.ImportStateRequest{ID: "dep1"}, &resp)
			var data ApplicationDeploymentResourceData
			resp.State.Get(context.Background(), &data)
			if resp.Diagnostics.HasError() || data.Autostart.ValueBool() != want {
				t.Errorf("import = %v, autostart = %v; expected %v", resp.Diagnostics, data.Autostart, want)
			}
		})
	}
}

// configs = {} removes all configs: the guard lets it through, and Read keeps {} so there is no diff.
func TestEmptyConfigsRemoveAll(t *testing.T) {
	configs := types.MapValueMust(types.StringType, map[string]attr.Value{"topic": types.StringValue("orders")})
	state := ApplicationDeploymentResourceData{Application: types.StringValue("a"), Environment: types.StringValue("e"), Configs: configs}
	plan := state
	plan.Configs = types.MapValueMust(types.StringType, map[string]attr.Value{})
	var diags diag.Diagnostics
	refuseClearingDeployment(&plan, &state, &diags)
	if diags.HasError() {
		t.Errorf("configs = {} refused: %v", diags)
	}

	ctx := context.Background()
	kept := ApplicationDeploymentResourceData{Configs: types.MapValueMust(types.StringType, map[string]attr.Value{})}
	mapResponseConfigsToData(ctx, &kept, "CONNECTOR", nil, nil)
	if kept.Configs.IsNull() || len(kept.Configs.Elements()) != 0 {
		t.Errorf("configs = %v, expected {} kept", kept.Configs)
	}
	unset := ApplicationDeploymentResourceData{Configs: types.MapNull(types.StringType)}
	mapResponseConfigsToData(ctx, &unset, "CONNECTOR", nil, nil)
	if !unset.Configs.IsNull() {
		t.Errorf("configs = %v, expected null", unset.Configs)
	}
}

// TestConnectorWithoutConfigs asserts that a Connector with only secret configs is not treated as
// one without configs: Platform Manager stores secrets as config rows and still offers START.
func TestConnectorWithoutConfigs(t *testing.T) {
	configs := types.MapValueMust(types.StringType, map[string]attr.Value{"topics": types.StringValue("t")})
	noConfigs := types.MapValueMust(types.StringType, map[string]attr.Value{})
	tests := []struct {
		name           string
		deploymentType string
		configs        types.Map
		secretKeys     types.Set
		expected       bool
	}{
		{name: "no configs and no secrets", deploymentType: "Connector", configs: noConfigs, secretKeys: stringSetValue(nil), expected: true},
		{name: "null configs and null secrets", deploymentType: "Connector", configs: types.MapNull(types.StringType), secretKeys: types.SetNull(types.StringType), expected: true},
		{name: "only secrets", deploymentType: "Connector", configs: noConfigs, secretKeys: stringSetValue([]string{"password"}), expected: false},
		{name: "only configs", deploymentType: "Connector", configs: configs, secretKeys: stringSetValue(nil), expected: false},
		{name: "KSML without configs", deploymentType: "Ksml", configs: noConfigs, secretKeys: stringSetValue(nil), expected: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := &ApplicationDeploymentResourceData{
				Type:             types.StringValue(tt.deploymentType),
				Configs:          tt.configs,
				SecretConfigKeys: tt.secretKeys,
			}
			if got := connectorWithoutConfigs(data); got != tt.expected {
				t.Errorf("connectorWithoutConfigs() = %v, want %v", got, tt.expected)
			}
		})
	}
}
