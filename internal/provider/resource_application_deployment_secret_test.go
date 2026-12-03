package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func stringMap(values map[string]string) types.Map {
	elements := map[string]attr.Value{}
	for key, value := range values {
		elements[key] = types.StringValue(value)
	}
	return types.MapValueMust(types.StringType, elements)
}

func stringSet(values ...string) types.Set {
	elements := []attr.Value{}
	for _, value := range values {
		elements = append(elements, types.StringValue(value))
	}
	return types.SetValueMust(types.StringType, elements)
}

// connectorDeployment is a Connector deployment with every attribute typed, so it can be set as a state.
func connectorDeployment(configs map[string]string) ApplicationDeploymentResourceData {
	return ApplicationDeploymentResourceData{
		Id: types.StringValue("dep1"), Application: types.StringValue("app1"), Environment: types.StringValue("env1"),
		Type: types.StringValue("Connector"), Configs: stringMap(configs),
		SecretConfigsWo: types.MapNull(types.StringType), SecretConfigKeys: stringSet(),
		TargetId: types.StringValue("kc1"), TargetVersion: types.StringNull(), Autostart: types.BoolValue(false),
	}
}

// requestBody marshals a request and returns its configs and its secretConfigKeys (nil when left out).
func deploymentRequestBody(t *testing.T, request any) (map[string]string, []string, bool) {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var fields struct {
		Configs          map[string]string `json:"configs"`
		SecretConfigKeys *[]string         `json:"secretConfigKeys"`
	}
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if fields.SecretConfigKeys == nil {
		return fields.Configs, nil, false
	}
	return fields.Configs, *fields.SecretConfigKeys, true
}

// Scenario 2: the create request merges both maps and lists the secret keys. Without secrets a
// Connector still sends secretConfigKeys = [], so a PASSWORD field in plain configs stays plain
// (scenario 6). KSML and FLINK_SQL never send the field: Platform Manager refuses it there.
func TestCreateRequestMergesSecretConfigs(t *testing.T) {
	ctx := context.Background()

	data := connectorDeployment(map[string]string{"a": "1"})
	request, err := createApplicationDeploymentRequestFromData(ctx, &data, map[string]string{"pw": "s"})
	if err != nil {
		t.Fatal(err)
	}
	configs, keys, sent := deploymentRequestBody(t, request)
	if configs["a"] != "1" || configs["pw"] != "s" || len(configs) != 2 {
		t.Errorf("configs = %v, want {a:1, pw:s}", configs)
	}
	if !sent || strings.Join(keys, ",") != "pw" {
		t.Errorf("secretConfigKeys = %v (sent %v), want [pw]", keys, sent)
	}

	request, err = createApplicationDeploymentRequestFromData(ctx, &data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, keys, sent = deploymentRequestBody(t, request); !sent || len(keys) != 0 {
		t.Errorf("secretConfigKeys = %v (sent %v), want []", keys, sent)
	}

	// A Connector created without configs sends neither field: Platform Manager refuses
	// secretConfigKeys without configs, and there is nothing to mark.
	empty := connectorDeployment(nil)
	empty.Configs = types.MapNull(types.StringType)
	request, err = createApplicationDeploymentRequestFromData(ctx, &empty, nil)
	if err != nil {
		t.Fatal(err)
	}
	if configs, keys, sent := deploymentRequestBody(t, request); sent || configs != nil {
		t.Errorf("no configs: configs = %v, secretConfigKeys = %v (sent %v), want both left out", configs, keys, sent)
	}

	ksml := ApplicationDeploymentResourceData{Type: types.StringValue("Ksml"), Definition: types.StringValue("d"),
		DeploymentSize: types.StringNull(), RestartPolicy: types.StringValue("never"), TargetId: types.StringNull(), TargetVersion: types.StringNull()}
	request, err = createApplicationDeploymentRequestFromData(ctx, &ksml, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, sent = deploymentRequestBody(t, request); sent {
		t.Error("secretConfigKeys sent for a KSML deployment")
	}
}

// Scenarios 4, 8 and 10: the update sends `*****` only for a secret Platform Manager already
// stores, and only while the version is unchanged; a bumped version or a new key sends the value, and
// a key left out of secret_configs_wo is left out of the request, so Platform Manager deletes it.
func TestUpdateRequestMasksStoredSecrets(t *testing.T) {
	version := func(v int64) types.Int64 { return types.Int64Value(v) }
	tests := []struct {
		name                      string
		stateVersion, planVersion types.Int64
		stored                    types.Set
		stateConfigs, planConfigs map[string]string
		secrets                   map[string]string
		wantConfigs               map[string]string
		wantKeys                  string
	}{
		{name: "plain change only keeps the stored secret", stateVersion: version(1), planVersion: version(1), stored: stringSet("pw"),
			stateConfigs: map[string]string{"a": "1"}, planConfigs: map[string]string{"a": "2"}, secrets: map[string]string{"pw": "s"},
			wantConfigs: map[string]string{"a": "2", "pw": "*****"}, wantKeys: "pw"},
		{name: "version bump sends the value", stateVersion: version(1), planVersion: version(2), stored: stringSet("pw"),
			stateConfigs: map[string]string{"a": "1"}, planConfigs: map[string]string{"a": "1"}, secrets: map[string]string{"pw": "new"},
			wantConfigs: map[string]string{"a": "1", "pw": "new"}, wantKeys: "pw"},
		{name: "first version after import sends the value", stateVersion: types.Int64Null(), planVersion: version(1), stored: stringSet("pw"),
			stateConfigs: map[string]string{"a": "1"}, planConfigs: map[string]string{"a": "1"}, secrets: map[string]string{"pw": "s"},
			wantConfigs: map[string]string{"a": "1", "pw": "s"}, wantKeys: "pw"},
		{name: "new key sends the value, stored key the mask", stateVersion: version(1), planVersion: version(1), stored: stringSet("pw"),
			stateConfigs: map[string]string{"a": "1"}, planConfigs: map[string]string{"a": "1"}, secrets: map[string]string{"pw": "s", "token": "t"},
			wantConfigs: map[string]string{"a": "1", "pw": "*****", "token": "t"}, wantKeys: "pw,token"},
		{name: "removed key is left out", stateVersion: version(1), planVersion: version(1), stored: stringSet("pw", "token"),
			stateConfigs: map[string]string{"a": "1"}, planConfigs: map[string]string{"a": "1"}, secrets: map[string]string{"token": "t"},
			wantConfigs: map[string]string{"a": "1", "token": "*****"}, wantKeys: "token"},
		{name: "secret back to plain", stateVersion: version(1), planVersion: version(1), stored: stringSet("pw"),
			stateConfigs: map[string]string{"a": "1"}, planConfigs: map[string]string{"a": "1", "pw": "plain"}, secrets: nil,
			wantConfigs: map[string]string{"a": "1", "pw": "plain"}, wantKeys: ""},
		{name: "plain to secret sends the value", stateVersion: types.Int64Null(), planVersion: version(1), stored: stringSet(),
			stateConfigs: map[string]string{"a": "1", "pw": "old"}, planConfigs: map[string]string{"a": "1"}, secrets: map[string]string{"pw": "old"},
			wantConfigs: map[string]string{"a": "1", "pw": "old"}, wantKeys: "pw"},
		{name: "no version at all still sends a key that is not stored", stateVersion: types.Int64Null(), planVersion: types.Int64Null(), stored: stringSet(),
			stateConfigs: map[string]string{"a": "1"}, planConfigs: map[string]string{"a": "1"}, secrets: map[string]string{"pw": "s"},
			wantConfigs: map[string]string{"a": "1", "pw": "s"}, wantKeys: "pw"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := connectorDeployment(tt.stateConfigs)
			state.SecretConfigsWoVersion, state.SecretConfigKeys = tt.stateVersion, tt.stored
			plan := connectorDeployment(tt.planConfigs)
			plan.SecretConfigsWoVersion = tt.planVersion
			request, err := createApplicationUpdateDeploymentRequestFromData(context.Background(), &plan, &state, tt.secrets)
			if err != nil {
				t.Fatal(err)
			}
			configs, keys, sent := deploymentRequestBody(t, request)
			if len(configs) != len(tt.wantConfigs) {
				t.Errorf("configs = %v, want %v", configs, tt.wantConfigs)
			}
			for key, want := range tt.wantConfigs {
				if configs[key] != want {
					t.Errorf("configs[%s] = %q, want %q", key, configs[key], want)
				}
			}
			if !sent || strings.Join(keys, ",") != tt.wantKeys {
				t.Errorf("secretConfigKeys = %v (sent %v), want [%s]", keys, sent, tt.wantKeys)
			}
		})
	}
}

// KSML and FLINK_SQL updates never send secretConfigKeys.
func TestUpdateRequestLeavesOutSecretConfigKeysForOtherTypes(t *testing.T) {
	for _, appType := range []string{"Ksml", webclient.FlinkSQLApplicationType} {
		data := ApplicationDeploymentResourceData{Type: types.StringValue(appType), DeploymentSize: types.StringValue("M"),
			TargetId: types.StringNull(), TargetVersion: types.StringNull()}
		request, err := createApplicationUpdateDeploymentRequestFromData(context.Background(), &data, &data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, sent := deploymentRequestBody(t, request); sent {
			t.Errorf("%s: secretConfigKeys sent", appType)
		}
	}
}

// Scenario 5: a read drops the keys Platform Manager lists as secrets, so `*****` never reaches
// `configs`, and records the secret keys. A Platform Manager without secrets gives an empty set.
func TestMapResponseDropsSecretConfigs(t *testing.T) {
	ctx := context.Background()
	data := connectorDeployment(map[string]string{"a": "1"})
	mapResponseConfigsToData(ctx, &data, "Connector", []webclient.Config{
		{ConfigKey: "a", ConfigValue: "1"}, {ConfigKey: "pw", ConfigValue: "*****"},
	}, []string{"pw"})
	if !data.Configs.Equal(stringMap(map[string]string{"a": "1"})) {
		t.Errorf("configs = %v, want {a:1}", data.Configs)
	}
	if !data.SecretConfigKeys.Equal(stringSet("pw")) {
		t.Errorf("secret_config_keys = %v, want [pw]", data.SecretConfigKeys)
	}

	old := connectorDeployment(map[string]string{"a": "1"})
	mapResponseConfigsToData(ctx, &old, "Connector", []webclient.Config{{ConfigKey: "a", ConfigValue: "1"}}, nil)
	if !old.SecretConfigKeys.Equal(stringSet()) {
		t.Errorf("secret_config_keys = %v, want []", old.SecretConfigKeys)
	}

	onlySecrets := connectorDeployment(map[string]string{})
	onlySecrets.Configs = types.MapNull(types.StringType)
	mapResponseConfigsToData(ctx, &onlySecrets, "Connector", []webclient.Config{{ConfigKey: "pw", ConfigValue: "*****"}}, []string{"pw"})
	if !onlySecrets.Configs.IsNull() {
		t.Errorf("configs = %v, want null when every config is a secret", onlySecrets.Configs)
	}
}

// configFor is a configuration of r's schema holding data.
func configFor(t *testing.T, r resource.Resource, data any) tfsdk.Config {
	t.Helper()
	state := stateFor(t, r, data)
	return tfsdk.Config{Schema: state.Schema, Raw: state.Raw}
}

// Scenario 11: a key in both maps fails at plan time, naming the key.
func TestValidateConfigRefusesAKeyInBothMaps(t *testing.T) {
	r := &applicationDeploymentResource{}
	tests := []struct {
		name    string
		configs map[string]string
		secrets map[string]string
		wantErr string
	}{
		{"separate keys", map[string]string{"a": "1"}, map[string]string{"pw": "s"}, ""},
		{"key in both", map[string]string{"a": "1", "pw": "p"}, map[string]string{"pw": "s"}, "pw"},
		{"no secrets", map[string]string{"pw": "p"}, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := connectorDeployment(tt.configs)
			if tt.secrets != nil {
				data.SecretConfigsWo = stringMap(tt.secrets)
			}
			resp := resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: configFor(t, r, &data)}, &resp)
			if tt.wantErr == "" {
				if resp.Diagnostics.HasError() {
					t.Errorf("unexpected error: %v", resp.Diagnostics)
				}
				return
			}
			if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), tt.wantErr) {
				t.Errorf("diagnostics = %v, want an error naming %q", resp.Diagnostics, tt.wantErr)
			}
			// Terraform prints the source line of the attribute an error points at, and both lines
			// can hold a secret, so the error points at no attribute.
			if _, withPath := resp.Diagnostics.Errors()[0].(diag.DiagnosticWithPath); withPath {
				t.Errorf("diagnostic %v points at an attribute", resp.Diagnostics.Errors()[0])
			}
		})
	}
}

// Scenario 13: secret keys and values are checked by the schema validators, before anything is sent.
func TestSecretConfigsValidators(t *testing.T) {
	ctx := context.Background()
	r := &applicationDeploymentResource{}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	if diags := schemaResp.Schema.ValidateImplementation(ctx); diags.HasError() {
		t.Fatalf("schema: %v", diags)
	}
	attribute := schemaResp.Schema.Attributes["secret_configs_wo"]
	if !attribute.IsWriteOnly() || !attribute.IsSensitive() {
		t.Error("secret_configs_wo must be write-only and sensitive")
	}
	// docs/adr/0002-deployment-configs-stay-sensitive.md
	if !schemaResp.Schema.Attributes["configs"].IsSensitive() {
		t.Error("configs must stay sensitive")
	}
	if !schemaResp.Schema.Attributes["secret_config_keys"].IsComputed() {
		t.Error("secret_config_keys must be computed")
	}

	tests := []struct {
		name    string
		secrets map[string]string
		wantErr bool
	}{
		{"valid", map[string]string{"connection.password": "s3cr3t"}, false},
		{"empty value", map[string]string{"pw": ""}, true},
		{"mask as value", map[string]string{"pw": "*****"}, true},
		{"colon in key", map[string]string{"a:b": "s"}, true},
		{"brace in key", map[string]string{"a{b": "s"}, true},
		{"dollar in key", map[string]string{"a$b": "s"}, true},
		{"space in key", map[string]string{"a b": "s"}, true},
		{"empty key", map[string]string{"": "s"}, true},
		{"built-in key", map[string]string{"Connector.Class": "s"}, true},
		{"key Platform Manager reads", map[string]string{"transforms": "s"}, true},
		{"topic creation key", map[string]string{"topic.creation.default.partitions": "s"}, true},
		{"reference as value", map[string]string{"pw": "${vault:path:key}"}, true},
		{"reference inside a value", map[string]string{"pw": "x${file:/a:b}y"}, true},
		{"dollar and braces without a provider", map[string]string{"pw": "pa$${word}"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := connectorDeployment(map[string]string{})
			data.SecretConfigsWo = stringMap(tt.secrets)
			config := configFor(t, r, &data)
			var value types.Map
			config.GetAttribute(ctx, path.Root("secret_configs_wo"), &value)
			failed := false
			for _, v := range attribute.(schema.MapAttribute).Validators {
				resp := &validator.MapResponse{}
				v.ValidateMap(ctx, validator.MapRequest{Path: path.Root("secret_configs_wo"), Config: config, ConfigValue: value}, resp)
				failed = failed || resp.Diagnostics.HasError()
				for _, d := range resp.Diagnostics {
					// Terraform would print the secret_configs_wo source line, which can hold secrets.
					if _, withPath := d.(diag.DiagnosticWithPath); withPath {
						t.Errorf("diagnostic %v points at an attribute", d)
					}
					for _, secret := range tt.secrets {
						if len(secret) > 1 && secret != secretConfigMask && strings.Contains(d.Detail(), secret) {
							t.Errorf("diagnostic %v shows a secret value", d)
						}
					}
				}
			}
			if failed != tt.wantErr {
				t.Errorf("validation failed = %v, want %v", failed, tt.wantErr)
			}
		})
	}
}

// planSecretKeys runs ModifyPlan without a client for a plan of data whose configuration holds secrets.
func planSecretKeys(t *testing.T, state *ApplicationDeploymentResourceData, plan ApplicationDeploymentResourceData, secrets types.Map) types.Set {
	t.Helper()
	ctx := context.Background()
	r := &applicationDeploymentResource{}
	plan.SecretConfigKeys = types.SetUnknown(types.StringType)
	planned := stateFor(t, r, &plan)
	configData := plan
	configData.SecretConfigsWo = secrets
	configData.SecretConfigKeys = types.SetNull(types.StringType)
	req := resource.ModifyPlanRequest{Config: configFor(t, r, &configData), Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: emptyState(t, r)}
	if state != nil {
		req.State = stateFor(t, r, state)
	}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(ctx, req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("ModifyPlan: %v", resp.Diagnostics)
	}
	var keys types.Set
	resp.Plan.GetAttribute(ctx, path.Root("secret_config_keys"), &keys)
	return keys
}

// Scenarios 8 and 10: the planned secret_config_keys follows the configured keys, so adding or
// removing a secret key shows a diff without a version bump.
func TestModifyPlanPlansSecretConfigKeys(t *testing.T) {
	state := connectorDeployment(map[string]string{"a": "1"})
	state.SecretConfigKeys = stringSet("pw")
	plan := connectorDeployment(map[string]string{"a": "1"})

	if got := planSecretKeys(t, &state, plan, stringMap(map[string]string{"pw": "s", "token": "t"})); !got.Equal(stringSet("pw", "token")) {
		t.Errorf("planned keys = %v, want [pw token]", got)
	}
	if got := planSecretKeys(t, &state, plan, types.MapNull(types.StringType)); !got.Equal(stringSet()) {
		t.Errorf("planned keys = %v, want []", got)
	}
	if got := planSecretKeys(t, nil, plan, types.MapUnknown(types.StringType)); !got.IsUnknown() {
		t.Errorf("planned keys = %v, want unknown", got)
	}
}

// A version bump or a key change with an autostart change still PATCHes.
func TestIsOnlyAutostartChangeSeesSecretChanges(t *testing.T) {
	state := connectorDeployment(map[string]string{"a": "1"})
	state.SecretConfigsWoVersion, state.SecretConfigKeys = types.Int64Value(1), stringSet("pw")

	plan := state
	plan.Autostart = types.BoolValue(true)
	if !isOnlyAutostartChange(&state, &plan) {
		t.Error("only autostart changed")
	}
	plan.SecretConfigsWoVersion = types.Int64Value(2)
	if isOnlyAutostartChange(&state, &plan) {
		t.Error("a version bump is a change")
	}
	plan = state
	plan.SecretConfigKeys = stringSet("pw", "token")
	if isOnlyAutostartChange(&state, &plan) {
		t.Error("a new secret key is a change")
	}

	// A state written by provider 3.3.0 has no secret_config_keys; with -refresh=false the plan has [].
	state.SecretConfigsWoVersion, state.SecretConfigKeys = types.Int64Null(), types.SetNull(types.StringType)
	plan = state
	plan.Autostart, plan.SecretConfigKeys = types.BoolValue(true), stringSet()
	if !isOnlyAutostartChange(&state, &plan) {
		t.Error("null and [] are the same keys")
	}
	plan.SecretConfigKeys = stringSet("pw")
	if isOnlyAutostartChange(&state, &plan) {
		t.Error("a secret key added to a null state is a change")
	}
}

// A secret on a KSML or FLINK_SQL deployment is refused before anything is sent.
func TestRefuseSecretsOnNonConnector(t *testing.T) {
	for appType, wantErr := range map[string]bool{"Connector": false, "Ksml": true, webclient.FlinkSQLApplicationType: true} {
		diags := refuseSecretConfigs(appType, map[string]string{"pw": "s"})
		if diags.HasError() != wantErr {
			t.Errorf("%s: error = %v, want %v", appType, diags, wantErr)
		}
		// No attribute: Terraform would print the secret_configs_wo source line, which can hold a secret.
		for _, d := range diags {
			if _, withPath := d.(diag.DiagnosticWithPath); withPath {
				t.Errorf("%s: diagnostic %v points at an attribute", appType, d)
			}
		}
		if diags := refuseSecretConfigs(appType, nil); diags.HasError() {
			t.Errorf("%s without secrets: %v", appType, diags)
		}
	}
}
