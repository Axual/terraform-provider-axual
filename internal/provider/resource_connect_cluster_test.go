package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func connectApi(authentication, username, password string) connectApiData {
	value := func(s string) types.String {
		if s == "" {
			return types.StringNull()
		}
		return types.StringValue(s)
	}
	return connectApiData{Authentication: value(authentication), Username: value(username), Password: value(password), Truststore: types.StringNull()}
}

func connectVault(url, roleId, secretId string) connectVaultData {
	return connectVaultData{Url: types.StringValue(url), Path: types.StringValue("connectors"), ApprolePath: types.StringValue("approle"),
		Namespace: types.StringNull(), RoleId: types.StringValue(roleId), SecretId: types.StringValue(secretId)}
}

func connectClusterBase() connectClusterData {
	return connectClusterData{
		Id:                 types.StringValue("cc-1"),
		InstanceId:         types.StringValue("instance"),
		ClusterId:          types.StringValue("cluster"),
		Name:               types.StringValue("kc-one"),
		Description:        types.StringValue("first"),
		ConnectUrl:         types.StringValue("http://connect:8083"),
		AuthMethod:         types.StringValue("MTLS"),
		OwnerGroupId:       types.StringValue("owner"),
		AuthorizedGroupIds: groupSet("a"),
		LogViewerUrl:       types.StringNull(),
	}
}

func patchKeysOf(patch map[string]any) []string {
	keys := patchKeys(patch)
	sort.Strings(keys)
	return keys
}

func TestConnectClusterPatchIsEmptyWithoutChanges(t *testing.T) {
	plan, state := connectClusterBase(), connectClusterBase()
	api, vault := connectApi("NO_AUTH", "", ""), connectVault("http://vault:8200", "role", "secret")

	if patch := connectClusterPatch(&plan, &state, api, api, vault, vault); len(patch) != 0 {
		t.Errorf("patch = %v, expected nothing", patch)
	}
}

func TestConnectClusterPatchSendsOnlyChangedFields(t *testing.T) {
	plan, state := connectClusterBase(), connectClusterBase()
	plan.Description = types.StringNull()
	plan.ConnectUrl = types.StringValue("http://connect-2:8083")
	plan.AuthorizedGroupIds = groupSet("a", "b")
	api, vault := connectApi("NO_AUTH", "", ""), connectVault("http://vault:8200", "role", "secret")

	patch := connectClusterPatch(&plan, &state, api, api, vault, vault)

	if got, want := patchKeysOf(patch), []string{"authorizedGroupIds", "connectUrl", "description"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, expected %v", got, want)
	}
	if patch["description"] != nil {
		t.Errorf("description = %v, expected null to clear it", patch["description"])
	}
	groups := patch["authorizedGroupIds"].([]string)
	sort.Strings(groups)
	if !reflect.DeepEqual(groups, []string{"a", "b"}) {
		t.Errorf("authorizedGroupIds = %v", groups)
	}
}

func TestConnectClusterPatchKeepsGroupsLeftOut(t *testing.T) {
	plan, state := connectClusterBase(), connectClusterBase()
	plan.AuthorizedGroupIds = types.SetUnknown(types.StringType)
	api, vault := connectApi("NO_AUTH", "", ""), connectVault("http://vault:8200", "role", "secret")

	if _, sent := connectClusterPatch(&plan, &state, api, api, vault, vault)["authorizedGroupIds"]; sent {
		t.Error("authorizedGroupIds sent for an unknown plan value")
	}
}

func TestConnectClusterPatchSendsRoleAndSecretTogether(t *testing.T) {
	plan, state := connectClusterBase(), connectClusterBase()
	api := connectApi("NO_AUTH", "", "")

	patch := connectClusterPatch(&plan, &state, api, api,
		connectVault("http://vault:8200", "role", "secret-2"), connectVault("http://vault:8200", "role", "secret"))

	if got, want := patchKeysOf(patch), []string{"roleId", "secretId"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, expected %v", got, want)
	}
	if patch["roleId"] != "role" || patch["secretId"] != "secret-2" {
		t.Errorf("patch = %v", patch)
	}
}

func TestConnectClusterPatchSendsSecretsAfterImport(t *testing.T) {
	plan, state := connectClusterBase(), connectClusterBase()
	api := connectApi("NO_AUTH", "", "")
	imported := connectVault("http://vault:8200", "", "")
	imported.RoleId, imported.SecretId = types.StringNull(), types.StringNull()

	patch := connectClusterPatch(&plan, &state, api, api, connectVault("http://vault:8200", "role", "secret"), imported)

	if got, want := patchKeysOf(patch), []string{"roleId", "secretId"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, expected %v", got, want)
	}
}

func TestConnectClusterPatchSendsTheLoginWithBasicAuth(t *testing.T) {
	plan, state := connectClusterBase(), connectClusterBase()
	vault := connectVault("http://vault:8200", "role", "secret")
	planApi := connectApi("BASIC_AUTH", "admin", "pw")
	stateApi := connectApi("NO_AUTH", "admin", "")

	patch := connectClusterPatch(&plan, &state, planApi, stateApi, vault, vault)

	if got, want := patchKeysOf(patch), []string{"connectApiAuthentication", "connectApiPassword", "connectApiUsername"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, expected %v", got, want)
	}
	if patch["connectApiUsername"] != "admin" || patch["connectApiPassword"] != "pw" {
		t.Errorf("patch = %v", patch)
	}
}

func TestConnectClusterPatchSendsOnlyANewPassword(t *testing.T) {
	plan, state := connectClusterBase(), connectClusterBase()
	vault := connectVault("http://vault:8200", "role", "secret")

	patch := connectClusterPatch(&plan, &state, connectApi("BASIC_AUTH", "admin", "new"), connectApi("BASIC_AUTH", "admin", "old"), vault, vault)

	if got, want := patchKeysOf(patch), []string{"connectApiPassword"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, expected %v", got, want)
	}
}

func TestCreateConnectClusterRequestLeavesOutEmptyValues(t *testing.T) {
	data := connectClusterBase()
	data.Description = types.StringNull()
	data.AuthorizedGroupIds = types.SetUnknown(types.StringType)

	body, err := json.Marshal(createConnectClusterRequest(&data, connectApi("NO_AUTH", "", ""), connectVault("http://vault:8200", "role", "secret")))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	_ = json.Unmarshal(body, &decoded)
	for _, key := range []string{"description", "authorizedGroupIds", "connectApiUsername", "connectApiPassword", "logViewerUrl", "connectorVaultNamespace"} {
		if _, present := decoded[key]; present {
			t.Errorf("%s was sent, expected it left out", key)
		}
	}
	for key, want := range map[string]string{"connectApiAuthentication": "NO_AUTH", "roleId": "role", "secretId": "secret", "connectorVaultApprolePath": "approle"} {
		if decoded[key] != want {
			t.Errorf("%s = %v, expected %s", key, decoded[key], want)
		}
	}
}

func TestMapConnectClusterKeepsTheSecrets(t *testing.T) {
	data := connectClusterBase()
	var diags diag.Diagnostics
	mapConnectClusterToData(context.Background(), &data, &webclient.ConnectClusterResponse{
		Id: "cc-1", Name: "kc-one", ConnectUrl: "http://connect:8083", AuthMethod: "SASL_SCRAM", OwnerGroupId: "owner",
		ConnectApiAuthentication: "BASIC_AUTH", ConnectApiUsername: "admin",
		VaultConfig: webclient.ConnectClusterVaultConfig{ConnectorVaultUrl: "http://vault:8200", ConnectorVaultPath: "connectors"},
	}, connectApi("BASIC_AUTH", "admin", "pw"), connectVault("http://vault:8200", "role", "secret"), &diags)
	if diags.HasError() {
		t.Fatal(diags)
	}

	api, vault := connectClusterParts(context.Background(), &data, &diags)
	if api.Password.ValueString() != "pw" || vault.RoleId.ValueString() != "role" || vault.SecretId.ValueString() != "secret" {
		t.Errorf("secrets lost: password %v, role %v, secret %v", api.Password, vault.RoleId, vault.SecretId)
	}
	if vault.ApprolePath.ValueString() != "approle" {
		t.Errorf("approle_path = %v, expected the default", vault.ApprolePath)
	}
	if !data.Description.IsNull() || !data.LogViewerUrl.IsNull() || !vault.Namespace.IsNull() {
		t.Error("empty optional values must be null")
	}
	if len(data.AuthorizedGroupIds.Elements()) != 0 || data.AuthorizedGroupIds.IsNull() {
		t.Errorf("authorized_group_ids = %v, expected an empty set", data.AuthorizedGroupIds)
	}
}

func connectClusterSchema(t *testing.T) (resource.SchemaResponse, resource.IdentitySchemaResponse) {
	t.Helper()
	r := &connectClusterResource{}
	var s resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &s)
	var i resource.IdentitySchemaResponse
	r.IdentitySchema(context.Background(), resource.IdentitySchemaRequest{}, &i)
	return s, i
}

func TestConnectClusterValidateConfig(t *testing.T) {
	s, _ := connectClusterSchema(t)
	objectType := s.Schema.Type().TerraformType(context.Background()).(tftypes.Object)
	apiType := objectType.AttributeTypes["connect_api"].(tftypes.Object)
	str := func(v string) tftypes.Value {
		if v == "" {
			return tftypes.NewValue(tftypes.String, nil)
		}
		return tftypes.NewValue(tftypes.String, v)
	}
	config := func(authentication, username, password string) tfsdk.Config {
		values := map[string]tftypes.Value{}
		for name, typ := range objectType.AttributeTypes {
			values[name] = tftypes.NewValue(typ, nil)
		}
		values["connect_api"] = tftypes.NewValue(apiType, map[string]tftypes.Value{
			"authentication": str(authentication), "username": str(username), "password": str(password), "truststore": str(""),
		})
		return tfsdk.Config{Schema: s.Schema, Raw: tftypes.NewValue(objectType, values)}
	}
	for name, tc := range map[string]struct {
		config tfsdk.Config
		error  string
	}{
		"basic auth complete":        {config("BASIC_AUTH", "admin", "pw"), ""},
		"basic auth no password":     {config("BASIC_AUTH", "admin", ""), "Missing password"},
		"basic auth no username":     {config("BASIC_AUTH", "", "pw"), "Missing username"},
		"no auth":                    {config("NO_AUTH", "", ""), ""},
		"password without basic":     {config("NO_AUTH", "", "pw"), "Password without BASIC_AUTH"},
		"default auth with password": {config("", "", "pw"), "Password without BASIC_AUTH"},
	} {
		t.Run(name, func(t *testing.T) {
			var resp resource.ValidateConfigResponse
			(&connectClusterResource{}).ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: tc.config}, &resp)
			got := ""
			for _, d := range resp.Diagnostics.Errors() {
				got += d.Summary()
			}
			if tc.error == "" && got != "" || tc.error != "" && !strings.Contains(got, tc.error) {
				t.Errorf("errors = %q, expected %q", got, tc.error)
			}
		})
	}
}

// connectClusterAPI answers the Kafka Connect cluster calls of one Instance-Cluster.
func connectClusterAPI(t *testing.T, clusters map[string]string) *webclient.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "/instances/i1/clusters/c1/kafka-connects"
		switch {
		case r.URL.Path == "/info":
			_, _ = w.Write([]byte(`{"version":"16.0.5"}`))
		case r.URL.Path == "/instances":
			_, _ = w.Write([]byte(`{"_embedded":{"instances":[{"uid":"i1","name":"Dev"}]},"page":{"totalPages":1}}`))
		case r.URL.Path == "/instances/i1":
			_, _ = w.Write([]byte(`{"uid":"i1","name":"Dev","instanceClusters":[{"cluster":{"uid":"c1"}}]}`))
		case r.URL.Path == base:
			var items []string
			for id, name := range clusters {
				items = append(items, `{"id":"`+id+`","name":"`+name+`"}`)
			}
			_, _ = w.Write([]byte(`{"_embedded":{"kafkaConnects":[` + strings.Join(items, ",") + `]},"page":{"totalPages":1}}`))
		case strings.HasPrefix(r.URL.Path, base+"/"):
			id := strings.TrimPrefix(r.URL.Path, base+"/")
			if name, ok := clusters[id]; ok {
				_, _ = w.Write([]byte(`{"id":"` + id + `","name":"` + name + `"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &webclient.Client{HTTPClient: srv.Client(), ApiURL: srv.URL}
}

func importConnectCluster(t *testing.T, c *webclient.Client, id string) (connectClusterIdentity, diag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	s, i := connectClusterSchema(t)
	resp := resource.ImportStateResponse{
		State:    tfsdk.State{Schema: s.Schema, Raw: tftypes.NewValue(s.Schema.Type().TerraformType(ctx), nil)},
		Identity: &tfsdk.ResourceIdentity{Schema: i.IdentitySchema, Raw: tftypes.NewValue(i.IdentitySchema.Type().TerraformType(ctx), nil)},
	}
	r := &connectClusterResource{provider: AxualProvider{client: c}}
	r.ImportState(ctx, resource.ImportStateRequest{ID: id}, &resp)
	var identity connectClusterIdentity
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.Identity.Get(ctx, &identity)...)
	}
	return identity, resp.Diagnostics
}

func TestConnectClusterImport(t *testing.T) {
	c := connectClusterAPI(t, map[string]string{"cc-1": "kc-one", "cc-2": "kc-two"})
	for importID, want := range map[string]string{
		"i1/c1/cc-1":        "cc-1",
		"i1/c1/kc-two":      "cc-2",
		"i1/c1/name:kc-one": "cc-1",
	} {
		t.Run(importID, func(t *testing.T) {
			identity, diags := importConnectCluster(t, c, importID)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if identity.Id.ValueString() != want || identity.InstanceId.ValueString() != "i1" || identity.ClusterId.ValueString() != "c1" {
				t.Errorf("identity = %+v, expected id %s", identity, want)
			}
		})
	}
	for _, importID := range []string{"i1/c1/missing", "cc-1", "i1//cc-1", "i1/c1/name:cc-1"} {
		t.Run("fails "+importID, func(t *testing.T) {
			if _, diags := importConnectCluster(t, c, importID); !diags.HasError() {
				t.Errorf("import of %q worked, expected an error", importID)
			}
		})
	}
}

func TestFindConnectClusters(t *testing.T) {
	c := connectClusterAPI(t, map[string]string{"cc-1": "kc-one", "cc-2": "kc-two"})

	found, err := findConnectClusters(context.Background(), c, map[string]string{"name": "TWO"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].id != "i1/c1/cc-2" || found[0].displayName != "kc-two" {
		t.Errorf("found = %+v", found)
	}

	all, err := findConnectClusters(context.Background(), c, map[string]string{"instance": "i1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Errorf("found %d, expected 2", len(all))
	}
}

// connectRuntimesAPI answers like a Platform Manager that serves Kafka Connect clusters on /runtimes, for
// the clusters of one Instance-Cluster. It fails the test on a call to the Kafka Connect endpoints.
func connectRuntimesAPI(t *testing.T, clusters map[string]string) *webclient.Client {
	t.Helper()
	runtime := func(id string) string {
		return `{"id":"` + id + `","type":"CONNECT","name":"` + clusters[id] + `","instanceId":"i1","clusterId":"c1"}`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/info":
			_, _ = w.Write([]byte(`{"version":"16.1.0-SNAPSHOT"}`))
		case r.URL.Path == "/instances/i1":
			_, _ = w.Write([]byte(`{"uid":"i1","name":"Dev","instanceClusters":[{"cluster":{"uid":"c1"}}]}`))
		case r.URL.Path == "/runtimes":
			q := r.URL.Query()
			if q.Get("type") != "CONNECT" {
				t.Errorf("query = %s, expected type=CONNECT", r.URL.RawQuery)
			}
			var items []string
			for id, name := range clusters {
				onInstance := !q.Has("instanceId") || q.Get("instanceId") == "i1"
				if onInstance && (!q.Has("name") || strings.EqualFold(q.Get("name"), name)) {
					items = append(items, runtime(id))
				}
			}
			_, _ = w.Write([]byte(`{"_embedded":{"runtimes":[` + strings.Join(items, ",") + `]},"page":{"totalPages":1}}`))
		case strings.HasPrefix(r.URL.Path, "/runtimes/"):
			id := strings.TrimPrefix(r.URL.Path, "/runtimes/")
			if _, ok := clusters[id]; ok {
				_, _ = w.Write([]byte(runtime(id)))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("request = %s, expected only /runtimes calls", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &webclient.Client{HTTPClient: srv.Client(), ApiURL: srv.URL}
}

// On Platform Manager 17.0.0 the import and the list read /runtimes, with the same results.
func TestConnectClusterImportAndListOnRuntimes(t *testing.T) {
	c := connectRuntimesAPI(t, map[string]string{"cc-1": "kc-one", "cc-2": "kc-two"})

	for importID, want := range map[string]string{"i1/c1/cc-1": "cc-1", "i1/c1/kc-two": "cc-2", "i1/c1/name:kc-one": "cc-1"} {
		t.Run("import "+importID, func(t *testing.T) {
			identity, diags := importConnectCluster(t, c, importID)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if identity.Id.ValueString() != want || identity.InstanceId.ValueString() != "i1" || identity.ClusterId.ValueString() != "c1" {
				t.Errorf("identity = %+v, expected id %s", identity, want)
			}
		})
	}
	for _, importID := range []string{"i1/c1/missing", "i2/c1/cc-1", "i1/c1/name:cc-1"} {
		t.Run("import fails "+importID, func(t *testing.T) {
			if _, diags := importConnectCluster(t, c, importID); !diags.HasError() {
				t.Errorf("import of %q worked, expected an error", importID)
			}
		})
	}

	t.Run("list by a part of the name", func(t *testing.T) {
		found, err := findConnectClusters(context.Background(), c, map[string]string{"name": "TWO"})
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 || found[0].id != "i1/c1/cc-2" || found[0].displayName != "kc-two" {
			t.Errorf("found = %+v", found)
		}
	})
	for name, filter := range map[string]map[string]string{"list of an instance": {"instance": "i1"}, "list of the tenant": {}} {
		t.Run(name, func(t *testing.T) {
			all, err := findConnectClusters(context.Background(), c, filter)
			if err != nil {
				t.Fatal(err)
			}
			if len(all) != 2 {
				t.Errorf("found %d, expected 2", len(all))
			}
		})
	}
}

func TestFindConnectClustersNeedsPlatformManager16(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":"15.0.11"}`))
	}))
	t.Cleanup(srv.Close)
	c := &webclient.Client{HTTPClient: srv.Client(), ApiURL: srv.URL}

	_, err := findConnectClusters(context.Background(), c, map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "needs Platform Manager 16.0.0") {
		t.Errorf("err = %v", err)
	}
}

func TestVaultPathPattern(t *testing.T) {
	for path, valid := range map[string]bool{
		"kafka-connect":    true,
		"a":                true,
		"axual/dta/alpha":  true,
		"/kafka-connect":   false,
		"kafka-connect/":   false,
		"/":                false,
		"//kafka-connect":  false,
		"axual/dta/alpha/": false,
	} {
		if got := vaultPathPattern.MatchString(path); got != valid {
			t.Errorf("%q: match = %v, expected %v", path, got, valid)
		}
	}
}

// An empty string is not the same as a missing value: Platform Manager stores neither, so Read gives null and the
// apply would fail with "inconsistent result". The schema stops "" at plan time instead.
func TestConnectClusterSchemaRefusesEmptyStrings(t *testing.T) {
	s, _ := connectClusterSchema(t)
	nested := func(parent, name string) schema.StringAttribute {
		return s.Schema.Attributes[parent].(schema.SingleNestedAttribute).Attributes[name].(schema.StringAttribute)
	}
	for _, c := range []struct {
		parent, name string
	}{
		{"connect_api", "username"},
		{"connect_api", "truststore"},
		{"vault", "path"},
		{"vault", "namespace"},
		{"vault", "approle_path"},
	} {
		t.Run(c.parent+"."+c.name, func(t *testing.T) {
			attribute := nested(c.parent, c.name)
			var diags diag.Diagnostics
			for _, v := range attribute.Validators {
				resp := validator.StringResponse{}
				v.ValidateString(context.Background(), validator.StringRequest{
					Path:        path.Root(c.parent).AtName(c.name),
					ConfigValue: types.StringValue(""),
				}, &resp)
				diags.Append(resp.Diagnostics...)
			}
			if !diags.HasError() {
				t.Errorf("%s.%s accepts \"\"", c.parent, c.name)
			}
		})
	}
}
