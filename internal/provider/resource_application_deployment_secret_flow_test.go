package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// secretPM is a fake Platform Manager for one Connector deployment that keeps configs the way
// AXPD-12256 does: the keys in secretConfigKeys are secrets, `*****` keeps a stored secret, a key left
// out is removed, and reads mask every secret.
type secretPM struct {
	mu       sync.Mutex
	version  string
	appType  string
	plain    map[string]string
	secrets  map[string]string
	requests []map[string]any
}

func (pm *secretPM) save(t *testing.T, body map[string]any) {
	configs := map[string]string{}
	if raw, ok := body["configs"].(map[string]any); ok {
		for key, value := range raw {
			configs[key] = value.(string)
		}
	}
	marked := map[string]bool{}
	if raw, ok := body["secretConfigKeys"].([]any); ok {
		for _, key := range raw {
			marked[key.(string)] = true
		}
	} else if body["configs"] != nil {
		t.Errorf("request with configs but without secretConfigKeys: %v", body)
	}
	plain, secrets := map[string]string{}, map[string]string{}
	for key, value := range configs {
		switch {
		case !marked[key]:
			plain[key] = value
		case value == secretConfigMask:
			stored, ok := pm.secrets[key]
			if !ok {
				t.Errorf("***** sent for %s, which has no stored secret", key)
			}
			secrets[key] = stored
		default:
			secrets[key] = value
		}
	}
	pm.plain, pm.secrets = plain, secrets
}

func (pm *secretPM) deployment() map[string]any {
	configs := []map[string]string{}
	for key, value := range pm.plain {
		configs = append(configs, map[string]string{"configKey": key, "configValue": value})
	}
	keys := []string{}
	for key := range pm.secrets {
		configs = append(configs, map[string]string{"configKey": key, "configValue": secretConfigMask})
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return map[string]any{
		"uid": "dep1", "targetId": "kc1", "configs": configs, "secretConfigKeys": keys,
		"_embedded": map[string]any{
			"application": map[string]any{"uid": "app1", "applicationType": pm.appType},
			"environment": map[string]any{"uid": "env1"},
		},
	}
}

func (pm *secretPM) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pm.mu.Lock()
		defer pm.mu.Unlock()
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch {
		case r.URL.Path == "/info":
			reply(map[string]string{"version": pm.version})
		case r.URL.Path == "/applications/app1":
			reply(map[string]string{"applicationType": pm.appType})
		case r.URL.Path == "/application_deployments/dep1/status":
			reply(map[string]any{"connectorState": map[string]string{"state": "Stopped"}})
		case r.URL.Path == "/application_deployments/search/findByApplicationAndEnvironment":
			reply(map[string]any{"_embedded": map[string]any{"application_deployments": []any{pm.deployment()}}})
		case r.Method == http.MethodGet && r.URL.Path == "/application_deployments/dep1":
			reply(pm.deployment())
		case r.Method == http.MethodPost && r.URL.Path == "/application_deployments",
			r.Method == http.MethodPatch && r.URL.Path == "/application_deployments/dep1":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("request body %s: %v", raw, err)
			}
			pm.requests = append(pm.requests, body)
			// ConnectorConfigSecretService.applyRequest refuses secret marks without configs.
			if _, marks := body["secretConfigKeys"]; marks && body["configs"] == nil {
				w.WriteHeader(http.StatusBadRequest)
				reply(map[string]string{"message": "secretConfigKeys can only be sent together with configs"})
				return
			}
			pm.save(t, body)
			if r.Method == http.MethodPost {
				w.Header().Set("Location", "/application_deployments/dep1")
				w.WriteHeader(http.StatusCreated)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func (pm *secretPM) lastRequest(t *testing.T) (map[string]any, []any) {
	t.Helper()
	if len(pm.requests) == 0 {
		t.Fatal("no request was sent")
	}
	last := pm.requests[len(pm.requests)-1]
	configs, _ := last["configs"].(map[string]any)
	keys, _ := last["secretConfigKeys"].([]any)
	return configs, keys
}

// deploymentConfig is the configuration of a Connector deployment on Kafka Connect cluster kc1.
func deploymentConfig(configs map[string]string, secrets map[string]string, version types.Int64) ApplicationDeploymentResourceData {
	data := ApplicationDeploymentResourceData{
		Id: types.StringNull(), Application: types.StringValue("app1"), Environment: types.StringValue("env1"),
		Type: types.StringNull(), Configs: stringMap(configs), Definition: types.StringNull(), DeploymentSize: types.StringNull(),
		RestartPolicy: types.StringNull(), TargetId: types.StringValue("kc1"), TargetVersion: types.StringNull(),
		SqlScript: types.StringNull(), GenerateTablesSql: types.BoolNull(), Autostart: types.BoolValue(false),
		SecretConfigsWo: types.MapNull(types.StringType), SecretConfigsWoVersion: version, SecretConfigKeys: types.SetNull(types.StringType),
	}
	if secrets != nil {
		data.SecretConfigsWo = stringMap(secrets)
	}
	return data
}

// plannedFrom is the plan of a configuration: computed values unknown, write-only values null, and
// secret_config_keys as ModifyPlan plans it.
func plannedFrom(config ApplicationDeploymentResourceData, prior *ApplicationDeploymentResourceData) ApplicationDeploymentResourceData {
	plan := config
	plan.SecretConfigKeys = plannedSecretConfigKeys(config.SecretConfigsWo)
	plan.SecretConfigsWo = types.MapNull(types.StringType)
	plan.Id, plan.Type, plan.DeploymentSize, plan.GenerateTablesSql = types.StringUnknown(), types.StringUnknown(), types.StringUnknown(), types.BoolUnknown()
	if prior != nil {
		plan.Id, plan.Type, plan.DeploymentSize, plan.GenerateTablesSql = prior.Id, prior.Type, prior.DeploymentSize, prior.GenerateTablesSql
	}
	return plan
}

// assertNoSecretInState fails when a secret value appears anywhere in the state.
func assertNoSecretInState(t *testing.T, state tfsdk.State, secrets ...string) {
	t.Helper()
	raw := state.Raw.String()
	for _, secret := range secrets {
		if strings.Contains(raw, secret) {
			t.Errorf("secret %q found in the state: %s", secret, raw)
		}
	}
}

// Create, plain update, version bump, key removal and refresh through the resource itself, against a
// Platform Manager that keeps secrets like AXPD-12256 does.
func TestDeploymentSecretConfigsLifecycle(t *testing.T) {
	ctx := context.Background()
	pm := &secretPM{version: "16.1.0-SNAPSHOT", appType: "Connector"}
	r := &applicationDeploymentResource{provider: AxualProvider{client: fakePM(t, pm.handler(t))}}

	// Create: both maps are merged and the secret key is listed.
	config := deploymentConfig(map[string]string{"a": "1"}, map[string]string{"pw": "first-secret"}, types.Int64Value(1))
	plan := plannedFrom(config, nil)
	planned := stateFor(t, r, &plan)
	createResp := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(ctx, resource.CreateRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}}, &createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatalf("Create: %v", createResp.Diagnostics)
	}
	configs, keys := pm.lastRequest(t)
	if configs["a"] != "1" || configs["pw"] != "first-secret" || len(keys) != 1 || keys[0] != "pw" {
		t.Errorf("POST configs %v, secretConfigKeys %v", configs, keys)
	}
	assertNoSecretInState(t, createResp.State, "first-secret", secretConfigMask)
	var created ApplicationDeploymentResourceData
	createResp.State.Get(ctx, &created)
	if !created.SecretConfigKeys.Equal(stringSet("pw")) || !created.Configs.Equal(stringMap(map[string]string{"a": "1"})) {
		t.Errorf("state configs %v, secret_config_keys %v", created.Configs, created.SecretConfigKeys)
	}

	update := func(prior ApplicationDeploymentResourceData, config ApplicationDeploymentResourceData) ApplicationDeploymentResourceData {
		t.Helper()
		plan := plannedFrom(config, &prior)
		planned := stateFor(t, r, &plan)
		resp := resource.UpdateResponse{State: stateFor(t, r, &prior)}
		r.Update(ctx, resource.UpdateRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: stateFor(t, r, &prior)}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("Update: %v", resp.Diagnostics)
		}
		assertNoSecretInState(t, resp.State, "first-secret", "second-secret", secretConfigMask)
		var updated ApplicationDeploymentResourceData
		resp.State.Get(ctx, &updated)
		return updated
	}

	// A plain change keeps the stored secret: `*****` is sent.
	state := update(created, deploymentConfig(map[string]string{"a": "2"}, map[string]string{"pw": "first-secret"}, types.Int64Value(1)))
	if configs, _ := pm.lastRequest(t); configs["pw"] != secretConfigMask || configs["a"] != "2" {
		t.Errorf("PATCH configs %v, want pw = *****", configs)
	}
	if pm.secrets["pw"] != "first-secret" {
		t.Errorf("stored secret = %q, want it kept", pm.secrets["pw"])
	}

	// A version bump sends the new value.
	state = update(state, deploymentConfig(map[string]string{"a": "2"}, map[string]string{"pw": "second-secret"}, types.Int64Value(2)))
	if pm.secrets["pw"] != "second-secret" {
		t.Errorf("stored secret = %q, want second-secret", pm.secrets["pw"])
	}

	// Refresh: the masked secret stays out of configs.
	readResp := resource.ReadResponse{State: stateFor(t, r, &state)}
	r.Read(ctx, resource.ReadRequest{State: stateFor(t, r, &state)}, &readResp)
	if readResp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", readResp.Diagnostics)
	}
	assertNoSecretInState(t, readResp.State, "second-secret", secretConfigMask)
	var read ApplicationDeploymentResourceData
	readResp.State.Get(ctx, &read)
	if !read.Configs.Equal(state.Configs) || !read.SecretConfigKeys.Equal(state.SecretConfigKeys) {
		t.Errorf("refresh changed configs %v or keys %v; want %v and %v", read.Configs, read.SecretConfigKeys, state.Configs, state.SecretConfigKeys)
	}

	// Removing the key (`secret_configs_wo = {}`) leaves it out of the PATCH, so Platform Manager deletes it.
	state = update(read, deploymentConfig(map[string]string{"a": "2"}, map[string]string{}, types.Int64Null()))
	if configs, keys := pm.lastRequest(t); configs["pw"] != nil || len(keys) != 0 {
		t.Errorf("PATCH configs %v, secretConfigKeys %v; want pw left out and []", configs, keys)
	}
	if _, ok := pm.secrets["pw"]; ok || !state.SecretConfigKeys.Equal(stringSet()) {
		t.Errorf("secret still stored (%v) or listed (%v)", pm.secrets, state.SecretConfigKeys)
	}
}

// modifyPlanWithSecrets runs ModifyPlan against pm for a configuration with a secret.
func modifyPlanWithSecrets(t *testing.T, pm *secretPM, prior *ApplicationDeploymentResourceData) resource.ModifyPlanResponse {
	t.Helper()
	r := &applicationDeploymentResource{provider: AxualProvider{client: fakePM(t, pm.handler(t))}}
	config := deploymentConfig(map[string]string{"a": "1"}, map[string]string{"pw": "s"}, types.Int64Value(1))
	plan := plannedFrom(config, prior)
	planned := stateFor(t, r, &plan)
	req := resource.ModifyPlanRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: emptyState(t, r)}
	if prior != nil {
		req.State = stateFor(t, r, prior)
	}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(context.Background(), req, &resp)
	return resp
}

// Secrets need a Platform Manager with AXPD-12256 (17.0.0), and a Connector.
func TestModifyPlanChecksSecretConfigs(t *testing.T) {
	resp := modifyPlanWithSecrets(t, &secretPM{version: "16.0.5", appType: "Connector"}, nil)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), "17.0.0") {
		t.Errorf("Platform Manager 16.0.5: diagnostics = %v, want a 17.0.0 error", resp.Diagnostics)
	}
	// Terraform prints the source line of the attribute an error points at; the secret_configs_wo line
	// can hold a secret, so the version error points at no attribute.
	for _, d := range resp.Diagnostics {
		if withPath, ok := d.(diag.DiagnosticWithPath); ok && !withPath.Path().Equal(path.Empty()) {
			t.Errorf("Platform Manager 16.0.5: diagnostic %v points at %s", d, withPath.Path())
		}
	}
	if resp := modifyPlanWithSecrets(t, &secretPM{version: "16.1.0-SNAPSHOT", appType: "Connector"}, nil); resp.Diagnostics.HasError() {
		t.Errorf("Platform Manager 16.1.0-SNAPSHOT: %v", resp.Diagnostics)
	}

	ksml := deploymentConfig(map[string]string{}, nil, types.Int64Null())
	ksml.Id, ksml.Type, ksml.Configs, ksml.SecretConfigKeys = types.StringValue("dep1"), types.StringValue("Ksml"), types.MapNull(types.StringType), stringSet()
	resp = modifyPlanWithSecrets(t, &secretPM{version: "16.1.0-SNAPSHOT", appType: "Ksml"}, &ksml)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), "only for Connector") {
		t.Errorf("KSML: diagnostics = %v, want the Connector-only error", resp.Diagnostics)
	}
	var keys types.Set
	resp.Plan.GetAttribute(context.Background(), path.Root("secret_config_keys"), &keys)
	if !keys.Equal(stringSet("pw")) {
		t.Errorf("planned keys = %v, want [pw]", keys)
	}
}

// Platform Manager marks new secrets only on a registered Kafka Connect cluster; a stored one stays allowed.
func TestModifyPlanRefusesNewSecretsOffKafkaConnect(t *testing.T) {
	axualConnect := types.StringValue(legacyAxualConnectTargetPrefix + "env1")
	stored := deploymentConfig(map[string]string{"a": "1"}, nil, types.Int64Value(1))
	stored.Id, stored.Type, stored.TargetId = types.StringValue("dep1"), types.StringValue("Connector"), axualConnect
	tests := []struct {
		name                string
		configured, planned types.String
		prior               *ApplicationDeploymentResourceData
		storedKeys          []string
		wantErr             bool
	}{
		{"Kafka Connect cluster", types.StringValue("kc1"), types.StringValue("kc1"), nil, nil, false},
		{"create without a target", types.StringNull(), types.StringUnknown(), nil, nil, true},
		{"target not known yet", types.StringUnknown(), types.StringUnknown(), nil, nil, false},
		{"Axual Connect, new key", types.StringNull(), axualConnect, &stored, nil, true},
		{"Axual Connect, stored key", types.StringNull(), axualConnect, &stored, []string{"pw"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pm := &secretPM{version: "16.1.0-SNAPSHOT", appType: "Connector"}
			r := &applicationDeploymentResource{provider: AxualProvider{client: fakePM(t, pm.handler(t))}}
			config := deploymentConfig(map[string]string{"a": "1"}, map[string]string{"pw": "s"}, types.Int64Value(1))
			config.TargetId = tt.configured
			var prior *ApplicationDeploymentResourceData
			if tt.prior != nil {
				p := *tt.prior
				p.SecretConfigKeys = stringSet(tt.storedKeys...)
				prior = &p
			}
			plan := plannedFrom(config, prior)
			plan.TargetId = tt.planned
			planned := stateFor(t, r, &plan)
			req := resource.ModifyPlanRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: emptyState(t, r)}
			if prior != nil {
				req.State = stateFor(t, r, prior)
			}
			resp := resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(context.Background(), req, &resp)
			got := false
			for _, d := range resp.Diagnostics.Errors() {
				got = got || d.Summary() == "Secret configs need a Kafka Connect cluster"
				if _, withPath := d.(diag.DiagnosticWithPath); withPath {
					t.Errorf("diagnostic %v points at an attribute", d)
				}
			}
			if got != tt.wantErr {
				t.Errorf("diagnostics = %v, want the Kafka Connect error: %v", resp.Diagnostics, tt.wantErr)
			}
		})
	}
}

// modifyPlanOnSecrets runs ModifyPlan for a configuration with configs and secrets (nil leaves
// secret_configs_wo out) over a state that stores the given secret keys.
func modifyPlanOnSecrets(t *testing.T, configs map[string]string, secrets map[string]string, storedKeys ...string) resource.ModifyPlanResponse {
	t.Helper()
	pm := &secretPM{version: "16.1.0-SNAPSHOT", appType: "Connector"}
	r := &applicationDeploymentResource{provider: AxualProvider{client: fakePM(t, pm.handler(t))}}
	prior := deploymentConfig(map[string]string{"a": "1"}, nil, types.Int64Null())
	prior.Id, prior.Type, prior.SecretConfigKeys = types.StringValue("dep1"), types.StringValue("Connector"), stringSet(storedKeys...)
	config := deploymentConfig(configs, secrets, types.Int64Null())
	plan := plannedFrom(config, &prior)
	planned := stateFor(t, r, &plan)
	req := resource.ModifyPlanRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: stateFor(t, r, &prior)}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(context.Background(), req, &resp)
	return resp
}

// A deployment that stores secrets, under a configuration without secret_configs_wo (after an import
// or `terraform query`), would lose them in the Vault. The plan warns, like a missing `configs`: an
// error would also stop `terraform apply -replace` and `terraform destroy`. Update refuses the change.
func TestModifyPlanWarnsDeletingSecretsWithoutSecretConfigs(t *testing.T) {
	tests := []struct {
		name        string
		configs     map[string]string
		secrets     map[string]string
		warnSummary string
	}{
		{"secret_configs_wo left out", map[string]string{"a": "1"}, nil, "Missing secret_configs_wo"},
		{"secret_configs_wo = {}", map[string]string{"a": "1"}, map[string]string{}, "Secrets will be deleted from the Connector Vault"},
		{"key removed from the map", map[string]string{"a": "1"}, map[string]string{"other": "s"}, "Secrets will be deleted from the Connector Vault"},
		{"key kept as a secret", map[string]string{"a": "1"}, map[string]string{"pw": "s"}, ""},
		{"key moved to configs", map[string]string{"a": "1", "pw": "plain"}, nil, "Secrets will be deleted from the Connector Vault"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := modifyPlanOnSecrets(t, tt.configs, tt.secrets, "pw")
			if resp.Diagnostics.HasError() {
				t.Fatalf("diagnostics = %v, want no error", resp.Diagnostics)
			}
			// Scenario 8 and the `terraform query` review point: a plan that deletes a stored secret warns, once.
			warnings := resp.Diagnostics.Warnings()
			if tt.warnSummary == "" {
				if len(warnings) > 0 {
					t.Fatalf("warnings = %v, want none", warnings)
				}
				return
			}
			if len(warnings) != 1 || warnings[0].Summary() != tt.warnSummary {
				t.Fatalf("warnings = %v, want one %q", warnings, tt.warnSummary)
			}
			if !strings.Contains(warnings[0].Detail(), `"pw"`) {
				t.Errorf("warning does not name the key: %v", warnings)
			}
			for _, d := range resp.Diagnostics {
				if withPath, ok := d.(diag.DiagnosticWithPath); ok && withPath.Path().Equal(path.Root("secret_configs_wo")) {
					t.Errorf("diagnostic %v points at secret_configs_wo", d)
				}
			}
		})
	}
	if resp := modifyPlanOnSecrets(t, map[string]string{"a": "1"}, nil); resp.Diagnostics.HasError() {
		t.Errorf("no stored secrets: %v", resp.Diagnostics)
	}
}

// A Connector deployment created without configs, as before secret_configs_wo: Platform Manager
// refuses secretConfigKeys without configs, so the create sends neither.
func TestDeploymentCreateWithoutConfigs(t *testing.T) {
	ctx := context.Background()
	pm := &secretPM{version: "16.1.0-SNAPSHOT", appType: "Connector"}
	r := &applicationDeploymentResource{provider: AxualProvider{client: fakePM(t, pm.handler(t))}}
	config := deploymentConfig(nil, nil, types.Int64Null())
	config.Configs = types.MapNull(types.StringType)
	plan := plannedFrom(config, nil)
	planned := stateFor(t, r, &plan)
	resp := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(ctx, resource.CreateRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Create: %v", resp.Diagnostics)
	}
	if _, marks := pm.requests[0]["secretConfigKeys"]; marks {
		t.Errorf("POST %v, want no secretConfigKeys", pm.requests[0])
	}
}

// Update checks again what ModifyPlan refuses: a stored secret is never deleted only because
// secret_configs_wo is not set.
func TestUpdateRefusesDeletingSecretsWithoutSecretConfigs(t *testing.T) {
	ctx := context.Background()
	pm := &secretPM{version: "16.1.0-SNAPSHOT", appType: "Connector",
		plain: map[string]string{"a": "1"}, secrets: map[string]string{"pw": "stored-secret"}}
	r := &applicationDeploymentResource{provider: AxualProvider{client: fakePM(t, pm.handler(t))}}
	prior := deploymentConfig(map[string]string{"a": "1"}, nil, types.Int64Null())
	prior.Id, prior.Type, prior.SecretConfigKeys = types.StringValue("dep1"), types.StringValue("Connector"), stringSet("pw")

	update := func(config ApplicationDeploymentResourceData) resource.UpdateResponse {
		t.Helper()
		plan := plannedFrom(config, &prior)
		planned := stateFor(t, r, &plan)
		resp := resource.UpdateResponse{State: stateFor(t, r, &prior)}
		r.Update(ctx, resource.UpdateRequest{Config: configFor(t, r, &config), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: stateFor(t, r, &prior)}, &resp)
		return resp
	}

	resp := update(deploymentConfig(map[string]string{"a": "2"}, nil, types.Int64Null()))
	if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Missing secret_configs_wo" {
		t.Fatalf("diagnostics = %v, want Missing secret_configs_wo", resp.Diagnostics)
	}
	if len(pm.requests) != 0 || pm.secrets["pw"] != "stored-secret" {
		t.Errorf("requests %v, stored secrets %v; want no request and the secret kept", pm.requests, pm.secrets)
	}

	// `secret_configs_wo = {}` deletes it on purpose.
	if resp := update(deploymentConfig(map[string]string{"a": "2"}, map[string]string{}, types.Int64Null())); resp.Diagnostics.HasError() {
		t.Fatalf("secret_configs_wo = {}: %v", resp.Diagnostics)
	}
	if _, ok := pm.secrets["pw"]; ok {
		t.Errorf("stored secrets %v, want pw deleted", pm.secrets)
	}
}
