package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// linkPM is a fake Platform Manager that answers GETs of the linked resources and records every request.
type linkPM struct {
	mu       sync.Mutex
	requests []string
}

func grantJSON(uid, status, app, env string) map[string]any {
	return map[string]any{"uid": uid, "status": status, "accessType": "Consumer", "_embedded": map[string]any{
		"application": map[string]any{"uid": app, "name": app},
		"stream":      map[string]any{"uid": "top1", "name": "orders"},
		"environment": map[string]any{"uid": env, "name": env},
	}}
}

func embeddedOwner(uid, app, env string) map[string]any {
	return map[string]any{"uid": uid, "_embedded": map[string]any{
		"application": map[string]any{"uid": app, "applicationType": "Ksml"},
		"environment": map[string]any{"uid": env},
	}}
}

var linkFixtures = map[string]any{
	"/applications/app1":            map[string]string{"applicationType": "Ksml"},
	"/stream_configs/tc1":           map[string]any{"uid": "tc1", "_embedded": map[string]any{"stream": map[string]any{"uid": "top1"}, "environment": map[string]any{"uid": "env1"}}},
	"/stream_configs/tc2":           map[string]any{"uid": "tc2", "_embedded": map[string]any{"stream": map[string]any{"uid": "top1"}, "environment": map[string]any{"uid": "env2"}}},
	"/application_principals/p1":    embeddedOwner("p1", "app1", "env1"),
	"/application_principals/p2":    embeddedOwner("p2", "app2", "env1"),
	"/application_credentials/c1":   map[string]any{"id": "c1", "application": map[string]any{"id": "app1"}, "environment": map[string]any{"id": "env1"}},
	"/application_credentials/c2":   map[string]any{"id": "c2", "application": map[string]any{"id": "app1"}, "environment": map[string]any{"id": "env2"}},
	"/application_deployments/dep1": embeddedOwner("dep1", "app1", "env1"),
	"/application_deployments/dep2": embeddedOwner("dep2", "app2", "env1"),
	"/application_access_grants/g1": grantJSON("g1", "Approved", "app1", "env1"),
	"/application_access_grants/g2": grantJSON("g2", "Pending", "app1", "env1"),
	"/application_access_grants/g3": grantJSON("g3", "Approved", "app1", "env2"),
}

func (pm *linkPM) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pm.mu.Lock()
		pm.requests = append(pm.requests, r.Method+" "+r.URL.Path)
		pm.mu.Unlock()
		if body, ok := linkFixtures[r.URL.Path]; ok && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}
}

func newLinkPM(t *testing.T) (*linkPM, AxualProvider) {
	pm := &linkPM{}
	return pm, AxualProvider{client: fakePM(t, pm.handler())}
}

// writes are the requests that are not a GET.
func (pm *linkPM) writes() []string {
	var out []string
	for _, r := range pm.requests {
		if !strings.HasPrefix(r, "GET ") {
			out = append(out, r)
		}
	}
	return out
}

func linkSet(values ...attr.Value) types.Set {
	return types.SetValueMust(types.StringType, values)
}

func TestWithOrderingHint(t *testing.T) {
	tests := map[string]string{
		`{"detail":"Please provide authentication information for the application before requesting access"}`: "application_principal or application_credential",
		"Cannot delete the last principal with active grants.":                                                "application_principal",
		"Applications are actively mapped to streams":                                                         "topic_config",
		"Select a target Kafka Connect cluster first.":                                                        "application_deployment",
		"Application credential cannot be deleted while the connector deployment is running.":                 "access_grants",
		"Application is currently deployed and can not be updated or deleted":                                 "access_grants",
		"Application does not have approved access on any stream":                                             "axual_application_access_grant_decision.<name>.grant_id",
		"Please first create and approve Application Access Grant for this application and environment":       "axual_application_access_grant_decision.<name>.grant_id",
		"No active Application Principal found":                                                               "application_principal on the grant",
	}
	for msg, want := range tests {
		got := withOrderingHint(msg)
		if !strings.HasPrefix(got, msg+"\n\n") || !strings.Contains(got, want) {
			t.Errorf("withOrderingHint(%q) = %q, want the message kept and a hint naming %q", msg, got, want)
		}
	}
	if got := withOrderingHint("status: 500, body: boom"); got != "status: 500, body: boom" {
		t.Errorf("an unknown message changed: %q", got)
	}
}

func TestLinkToCheck(t *testing.T) {
	tests := []struct {
		name        string
		plan, state types.String
		want        bool
	}{
		{"null", types.StringNull(), types.StringValue("a"), false},
		{"unknown", types.StringUnknown(), types.StringNull(), false},
		{"empty", types.StringValue(""), types.StringNull(), false},
		{"unchanged", types.StringValue("a"), types.StringValue("a"), false},
		{"new on create", types.StringValue("a"), types.StringNull(), true},
		{"changed", types.StringValue("b"), types.StringValue("a"), true},
	}
	for _, tt := range tests {
		if _, got := linkToCheck(tt.plan, tt.state); got != tt.want {
			t.Errorf("%s: linkToCheck = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestGrantIDsSkipsNullAndUnknown(t *testing.T) {
	var diags diag.Diagnostics
	ctx := context.Background()
	if ids := grantIDs(ctx, types.SetNull(types.StringType), &diags); ids != nil {
		t.Errorf("null set: %v", ids)
	}
	if ids := grantIDs(ctx, types.SetUnknown(types.StringType), &diags); ids != nil {
		t.Errorf("unknown set: %v", ids)
	}
	ids := grantIDs(ctx, linkSet(types.StringValue("g1"), types.StringUnknown(), types.StringNull(), types.StringValue("")), &diags)
	if diags.HasError() || len(ids) != 1 || ids[0] != "g1" {
		t.Errorf("grantIDs = %v (%v), want only g1", ids, diags)
	}
	if accessGrantsChanged(types.SetUnknown(types.StringType), types.SetNull(types.StringType)) ||
		accessGrantsChanged(types.SetNull(types.StringType), linkSet(types.StringValue("g1"))) ||
		!accessGrantsChanged(linkSet(types.StringValue("g1")), types.SetNull(types.StringType)) {
		t.Error("accessGrantsChanged: unknown and null must count as no change, a new known list as a change")
	}
}

func TestLinkChecksOwnership(t *testing.T) {
	_, p := newLinkPM(t)
	at := path.Root("link")
	checks := map[string]func(id string, diags *diag.Diagnostics){
		"topic config": func(id string, d *diag.Diagnostics) { checkTopicConfigLink(p, at, id, "top1", "env1", d) },
		"principal":    func(id string, d *diag.Diagnostics) { checkPrincipalLink(p, at, id, "app1", "env1", d) },
		"credential":   func(id string, d *diag.Diagnostics) { checkCredentialLink(p, at, id, "app1", "env1", d) },
		"deployment":   func(id string, d *diag.Diagnostics) { checkDeploymentLink(p, at, id, "app1", "env1", d) },
	}
	ids := map[string][2]string{"topic config": {"tc1", "tc2"}, "principal": {"p1", "p2"}, "credential": {"c1", "c2"}, "deployment": {"dep1", "dep2"}}
	for kind, check := range checks {
		var ok, other, missing diag.Diagnostics
		check(ids[kind][0], &ok)
		check(ids[kind][1], &other)
		check("nope", &missing)
		if ok.HasError() {
			t.Errorf("%s of the same owner: %v", kind, ok)
		}
		if !other.HasError() || !strings.Contains(other.Errors()[0].Summary(), "another") {
			t.Errorf("%s of another owner: %v, want an error", kind, other)
		}
		if !missing.HasError() || !strings.Contains(missing.Errors()[0].Summary(), "not found") {
			t.Errorf("%s that does not exist: %v, want not found", kind, missing)
		}
		if e, ok := other.Errors()[0].(diag.DiagnosticWithPath); !ok || !e.Path().Equal(at) {
			t.Errorf("%s: the error is not on the link attribute", kind)
		}
	}
}

func TestCheckAccessGrants(t *testing.T) {
	ctx := context.Background()
	at := path.Root("access_grants")
	pm, p := newLinkPM(t)
	run := func(set types.Set, mustBeApproved bool) diag.Diagnostics {
		var d diag.Diagnostics
		checkAccessGrants(ctx, p, at, set, "app1", "env1", mustBeApproved, &d)
		return d
	}
	if d := run(linkSet(types.StringValue("g1")), true); d.HasError() {
		t.Errorf("approved grant: %v", d)
	}
	d := run(linkSet(types.StringValue("g1"), types.StringValue("g2")), true)
	if !d.HasError() || !strings.Contains(d.Errors()[0].Summary(), "Pending, not Approved") ||
		!strings.Contains(d.Errors()[0].Detail(), "g2") || !strings.Contains(d.Errors()[0].Detail(), "axual_application_access_grant_decision.<name>.grant_id") {
		t.Errorf("pending grant before a start: %v", d)
	}
	if d := run(linkSet(types.StringValue("g2")), false); d.HasError() {
		t.Errorf("pending grant without a start (autostart = false): %v", d)
	}
	if d := run(linkSet(types.StringValue("g3")), false); !d.HasError() || !strings.Contains(d.Errors()[0].Summary(), "another application or environment") {
		t.Errorf("grant of another environment: %v", d)
	}
	if d := run(linkSet(types.StringValue("nope")), false); !d.HasError() || !strings.Contains(d.Errors()[0].Summary(), "not found") {
		t.Errorf("missing grant: %v", d)
	}
	pm.requests = nil
	run(types.SetUnknown(types.StringType), true)
	run(types.SetNull(types.StringType), true)
	run(linkSet(types.StringUnknown()), true)
	if len(pm.requests) != 0 {
		t.Errorf("null or unknown access_grants sent %v", pm.requests)
	}
}

// ksmlDeployment is a KSML deployment without a target, as configured.
func ksmlDeployment(autostart bool, grants types.Set) ApplicationDeploymentResourceData {
	data := deploymentConfig(nil, nil, types.Int64Null())
	data.Configs, data.TargetId = types.MapNull(types.StringType), types.StringNull()
	data.Definition = types.StringValue("pipelines: {}")
	data.Autostart = types.BoolValue(autostart)
	data.AccessGrants = grants
	return data
}

// A pending grant fails the create before the deployment is created, so nothing is started.
func TestDeploymentCreateRefusesAPendingGrantBeforeAnyWrite(t *testing.T) {
	pm, p := newLinkPM(t)
	r := &applicationDeploymentResource{provider: p}
	config := ksmlDeployment(true, linkSet(types.StringValue("g2")))
	plan := plannedFrom(config, nil)
	planned := stateFor(t, r, &plan)
	resp := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), "not Approved") {
		t.Fatalf("Create: %v, want the not Approved error", resp.Diagnostics)
	}
	if w := pm.writes(); len(w) != 0 {
		t.Errorf("Create sent %v before failing", w)
	}
}

func updateDeployment(t *testing.T, r *applicationDeploymentResource, prior, config ApplicationDeploymentResourceData) resource.UpdateResponse {
	t.Helper()
	plan := plannedFrom(config, &prior)
	planned := stateFor(t, r, &plan)
	current := stateFor(t, r, &prior)
	resp := resource.UpdateResponse{State: current}
	r.Update(context.Background(), resource.UpdateRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: current}, &resp)
	return resp
}

// Adding access_grants to a deployment changes nothing on the platform: only the grant is read.
func TestDeploymentLinkOnlyUpdateSendsNoWrite(t *testing.T) {
	for _, autostart := range []bool{true, false} {
		pm, p := newLinkPM(t)
		r := &applicationDeploymentResource{provider: p}
		prior := ksmlDeployment(autostart, types.SetNull(types.StringType))
		prior.Id, prior.Type = types.StringValue("dep1"), types.StringValue("Ksml")
		prior.DeploymentSize, prior.GenerateTablesSql = types.StringNull(), types.BoolNull()
		// A pending grant is fine: nothing is started by this update.
		resp := updateDeployment(t, r, prior, ksmlDeployment(autostart, linkSet(types.StringValue("g2"))))
		if resp.Diagnostics.HasError() {
			t.Fatalf("autostart=%v: Update: %v", autostart, resp.Diagnostics)
		}
		if len(pm.requests) != 1 || pm.requests[0] != "GET /application_access_grants/g2" {
			t.Errorf("autostart=%v: Update sent %v, want only the grant read", autostart, pm.requests)
		}
		var saved ApplicationDeploymentResourceData
		resp.State.Get(context.Background(), &saved)
		if len(saved.AccessGrants.Elements()) != 1 {
			t.Errorf("autostart=%v: access_grants not saved: %v", autostart, saved.AccessGrants)
		}
	}
}

func TestDeploymentLinkUpdateRefusesAGrantOfAnotherEnvironment(t *testing.T) {
	_, p := newLinkPM(t)
	r := &applicationDeploymentResource{provider: p}
	prior := ksmlDeployment(false, types.SetNull(types.StringType))
	prior.Id, prior.Type = types.StringValue("dep1"), types.StringValue("Ksml")
	prior.DeploymentSize, prior.GenerateTablesSql = types.StringNull(), types.BoolNull()
	resp := updateDeployment(t, r, prior, ksmlDeployment(false, linkSet(types.StringValue("g3"))))
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), "another application or environment") {
		t.Errorf("Update: %v, want the ownership error", resp.Diagnostics)
	}
}

func stateResourceData(state string, grants types.Set) applicationDeploymentStateResourceData {
	return applicationDeploymentStateResourceData{Id: types.StringValue("dep1"), ApplicationDeployment: types.StringValue("dep1"),
		State: types.StringValue(state), CurrentState: types.StringUnknown(), AccessGrants: grants}
}

// A pending grant fails the state resource before START is sent.
func TestStateResourceRefusesAPendingGrantBeforeStart(t *testing.T) {
	pm, p := newLinkPM(t)
	r := &applicationDeploymentStateResource{provider: p}
	planned := stateFor(t, r, stateResourceData(deploymentStateRunning, linkSet(types.StringValue("g2"))))
	resp := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), "not Approved") {
		t.Fatalf("Create: %v, want the not Approved error", resp.Diagnostics)
	}
	want := []string{"GET /application_deployments/dep1", "GET /application_access_grants/g2"}
	if strings.Join(pm.requests, ",") != strings.Join(want, ",") {
		t.Errorf("requests %v, want %v", pm.requests, want)
	}
	if !resp.State.Raw.IsNull() {
		t.Error("the refused create was saved")
	}
}

// Changing only access_grants on a running deployment reads the grant and the deployment, nothing else.
func TestStateResourceLinkOnlyUpdateSendsNothing(t *testing.T) {
	pm, p := newLinkPM(t)
	r := &applicationDeploymentStateResource{provider: p}
	prior := stateResourceData(deploymentStateRunning, types.SetNull(types.StringType))
	prior.CurrentState = types.StringValue("Running")
	current := stateFor(t, r, prior)
	planned := stateFor(t, r, stateResourceData(deploymentStateRunning, linkSet(types.StringValue("g2"))))
	resp := resource.UpdateResponse{State: current}
	r.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: current}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Update: %v", resp.Diagnostics)
	}
	if w := pm.writes(); len(w) != 0 {
		t.Errorf("Update sent %v", w)
	}
	for _, req := range pm.requests {
		if strings.HasSuffix(req, "/status") {
			t.Errorf("Update read the status (%s): it must not run apply", req)
		}
	}
	var saved applicationDeploymentStateResourceData
	resp.State.Get(context.Background(), &saved)
	if saved.CurrentState.ValueString() != "Running" || len(saved.AccessGrants.Elements()) != 1 {
		t.Errorf("saved %+v", saved)
	}
}

func principalData(link types.String) applicationPrincipalResourceData {
	return applicationPrincipalResourceData{Principal: types.StringValue("CN=app1"), PrivateKey: types.StringNull(),
		Application: types.StringValue("app1"), Environment: types.StringValue("env1"), Custom: types.BoolValue(false),
		Active: types.BoolValue(true), Id: types.StringValue("p1"), ApplicationDeployment: link}
}

// Setting application_deployment on a principal reads the deployment and sends nothing.
func TestPrincipalLinkOnlyUpdate(t *testing.T) {
	for _, tt := range []struct{ dep, wantErr string }{{"dep1", ""}, {"dep2", "another application or environment"}} {
		pm, p := newLinkPM(t)
		r := &applicationPrincipalResource{provider: p}
		current := stateFor(t, r, principalData(types.StringNull()))
		planned := stateFor(t, r, principalData(types.StringValue(tt.dep)))
		resp := resource.UpdateResponse{State: current}
		r.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: current}, &resp)
		if tt.wantErr == "" && resp.Diagnostics.HasError() || tt.wantErr != "" && (!resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), tt.wantErr)) {
			t.Errorf("%s: Update: %v, want %q", tt.dep, resp.Diagnostics, tt.wantErr)
		}
		if len(pm.requests) != 1 || pm.requests[0] != "GET /application_deployments/"+tt.dep {
			t.Errorf("%s: Update sent %v, want only the deployment read", tt.dep, pm.requests)
		}
	}
}

func credentialData(link types.String) applicationCredentialResourceData {
	return applicationCredentialResourceData{Id: types.StringValue("c1"), ApplicationId: types.StringValue("app1"),
		EnvironmentId: types.StringValue("env1"), Target: types.StringValue("kc1"), UserName: types.StringValue("u"),
		Password: types.StringValue("pw"), Clusters: types.StringValue("cl"), Description: types.StringValue("d"),
		AuthProvider: types.StringValue("SCRAM"), Types: []types.String{types.StringValue("SCRAM_SHA_512")}, ApplicationDeployment: link}
}

// Setting application_deployment on a credential keeps it: the credential cannot be updated otherwise.
func TestCredentialLinkOnlyUpdate(t *testing.T) {
	pm, p := newLinkPM(t)
	r := &applicationCredentialResource{provider: p}
	current := stateFor(t, r, credentialData(types.StringNull()))
	planned := stateFor(t, r, credentialData(types.StringValue("dep1")))
	resp := resource.UpdateResponse{State: current}
	r.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: current}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Update: %v", resp.Diagnostics)
	}
	if len(pm.requests) != 1 || pm.requests[0] != "GET /application_deployments/dep1" {
		t.Errorf("Update sent %v, want only the deployment read", pm.requests)
	}
	var saved applicationCredentialResourceData
	resp.State.Get(context.Background(), &saved)
	if saved.ApplicationDeployment.ValueString() != "dep1" || saved.Password.ValueString() != "pw" {
		t.Errorf("saved %+v", saved)
	}

	moved := credentialData(types.StringValue("dep1"))
	moved.Target = types.StringValue("kc2")
	planned = stateFor(t, r, moved)
	resp = resource.UpdateResponse{State: current}
	r.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: current}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "does not allow update") {
		t.Errorf("a target change: %v, want the old refusal", resp.Diagnostics)
	}
}

func grantData(principal, topicConfig types.String) applicationAccessGrantData {
	return applicationAccessGrantData{Id: types.StringValue("g1"), ApplicationId: types.StringValue("app1"),
		TopicId: types.StringValue("top1"), EnvironmentId: types.StringValue("env1"), Status: types.StringValue("Approved"),
		AccessType: types.StringValue("CONSUMER"), RequestAgain: types.StringNull(),
		decisionFields:       decisionFields{DecisionReason: types.StringNull(), DecidedAt: types.StringNull(), DecidedBy: types.StringNull()},
		TopicConfig:          topicConfig,
		ApplicationPrincipal: principal, ApplicationCredential: types.StringNull()}
}

// A principal rotated to a new id is a link-only change of the grant: no write, no new grant.
func TestGrantLinkOnlyUpdateSendsNoWrite(t *testing.T) {
	pm, p := newLinkPM(t)
	r := &applicationAccessGrantResource{provider: p}
	current := stateFor(t, r, grantData(types.StringValue("p-old"), types.StringNull()))
	planned := stateFor(t, r, grantData(types.StringValue("p1"), types.StringValue("tc1")))
	resp := resource.UpdateResponse{State: current}
	r.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: current}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Update: %v", resp.Diagnostics)
	}
	if w := pm.writes(); len(w) != 0 {
		t.Errorf("Update sent %v", w)
	}

	planned = stateFor(t, r, grantData(types.StringValue("p1"), types.StringValue("tc2")))
	resp = resource.UpdateResponse{State: current}
	r.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: current}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), "another topic or environment") {
		t.Errorf("topic config of another environment: %v", resp.Diagnostics)
	}
}

// A principal whose activation fails is still saved to state, so the next apply can replace it.
func TestPrincipalCreateKeepsThePrincipalWhenActivationFails(t *testing.T) {
	var p AxualProvider
	p.client = fakePM(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/application_principals":
			_ = json.NewEncoder(w).Encode(p.client.ApiURL + "/application_principals/new1")
		case r.Method == http.MethodGet && r.URL.Path == "/applications/app1":
			_ = json.NewEncoder(w).Encode(map[string]string{"applicationType": "Connector"})
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"Private key not found in Vault for the principal to be activated"}`))
		}
	})
	r := &applicationPrincipalResource{provider: p}
	data := principalData(types.StringNull())
	data.Id = types.StringNull()
	config := stateFor(t, r, data)
	resp := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Config: tfsdk.Config{Schema: config.Schema, Raw: config.Raw}}, &resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "application_deployment") {
		t.Fatalf("Create: %v, want the activation error with the hint", resp.Diagnostics)
	}
	var saved applicationPrincipalResourceData
	if diags := resp.State.Get(context.Background(), &saved); diags.HasError() || saved.Id.ValueString() != "new1" {
		t.Errorf("state id = %q (%v), want new1", saved.Id.ValueString(), diags)
	}
}

func modifyPlanLinks(t *testing.T, r resource.ResourceWithModifyPlan, prior, planned any) resource.ModifyPlanResponse {
	t.Helper()
	p := stateFor(t, r, planned)
	state := emptyState(t, r)
	if prior != nil {
		state = stateFor(t, r, prior)
	}
	resp := resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: p.Schema, Raw: p.Raw}}
	r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{Plan: tfsdk.Plan{Schema: p.Schema, Raw: p.Raw}, State: state}, &resp)
	return resp
}

// A wrong link fails the plan when the link and the owners are known, on create and on update.
func TestLinksAreCheckedInThePlan(t *testing.T) {
	unknownApp := principalData(types.StringValue("dep2"))
	unknownApp.Application = types.StringUnknown()
	cases := []struct {
		name         string
		r            func(AxualProvider) resource.ResourceWithModifyPlan
		prior, plan  any
		wantErr      string
		wantRequests int
	}{
		{"principal create", func(p AxualProvider) resource.ResourceWithModifyPlan {
			return &applicationPrincipalResource{provider: p}
		},
			nil, principalData(types.StringValue("dep2")), "another application or environment", 1},
		{"principal update", func(p AxualProvider) resource.ResourceWithModifyPlan {
			return &applicationPrincipalResource{provider: p}
		},
			principalData(types.StringNull()), principalData(types.StringValue("dep2")), "another application or environment", 1},
		{"principal good link", func(p AxualProvider) resource.ResourceWithModifyPlan {
			return &applicationPrincipalResource{provider: p}
		},
			principalData(types.StringNull()), principalData(types.StringValue("dep1")), "", 1},
		{"principal unchanged link", func(p AxualProvider) resource.ResourceWithModifyPlan {
			return &applicationPrincipalResource{provider: p}
		},
			principalData(types.StringValue("dep2")), principalData(types.StringValue("dep2")), "", 0},
		{"principal unknown application", func(p AxualProvider) resource.ResourceWithModifyPlan {
			return &applicationPrincipalResource{provider: p}
		},
			nil, unknownApp, "", 0},
		{"credential update", func(p AxualProvider) resource.ResourceWithModifyPlan {
			return &applicationCredentialResource{provider: p}
		},
			credentialData(types.StringNull()), credentialData(types.StringValue("dep2")), "another application or environment", 1},
		{"grant update", func(p AxualProvider) resource.ResourceWithModifyPlan {
			return &applicationAccessGrantResource{provider: p}
		},
			grantData(types.StringValue("p1"), types.StringNull()), grantData(types.StringValue("p1"), types.StringValue("tc2")), "another topic or environment", 1},
		{"grant create", func(p AxualProvider) resource.ResourceWithModifyPlan {
			return &applicationAccessGrantResource{provider: p}
		},
			nil, grantData(types.StringValue("p2"), types.StringNull()), "another application or environment", 1},
	}
	for _, tt := range cases {
		pm, p := newLinkPM(t)
		resp := modifyPlanLinks(t, tt.r(p), tt.prior, tt.plan)
		if tt.wantErr == "" && resp.Diagnostics.HasError() || tt.wantErr != "" && (!resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), tt.wantErr)) {
			t.Errorf("%s: %v, want %q", tt.name, resp.Diagnostics, tt.wantErr)
		}
		if len(pm.requests) != tt.wantRequests {
			t.Errorf("%s: requests %v, want %d", tt.name, pm.requests, tt.wantRequests)
		}
		if w := pm.writes(); len(w) != 0 {
			t.Errorf("%s: the plan sent %v", tt.name, w)
		}
	}
}

// A grant that can't be read fails the decision's topic_config check, it is not skipped.
func TestDecisionLinkCheckReportsAFailedGrantRead(t *testing.T) {
	_, p := newLinkPM(t)
	r := &grantDecisionResource{provider: p}
	var diags diag.Diagnostics
	r.checkLinks(grantDecisionData{GrantId: types.StringValue("gone"), Topic: types.StringUnknown(), Environment: types.StringUnknown(),
		TopicConfig: types.StringValue("tc1")}, grantDecisionData{}, &diags)
	if !diags.HasError() || !strings.Contains(diags.Errors()[0].Summary(), "not found") {
		t.Errorf("diags %v, want the not found error", diags)
	}
}

// A deployment that can't be read fails the access_grants check, it is not skipped.
func TestStateResourceReportsAFailedDeploymentRead(t *testing.T) {
	_, p := newLinkPM(t)
	r := &applicationDeploymentStateResource{provider: p}
	data := stateResourceData(deploymentStateRunning, linkSet(types.StringValue("g1")))
	data.ApplicationDeployment = types.StringValue("gone")
	var diags diag.Diagnostics
	r.checkAccessGrants(context.Background(), &data, types.SetNull(types.StringType), &diags)
	if !diags.HasError() || !strings.Contains(diags.Errors()[0].Summary(), "not found") {
		t.Errorf("diags %v, want the not found error", diags)
	}
}
