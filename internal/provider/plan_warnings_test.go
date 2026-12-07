package provider

import (
	webclient "axual-webclient"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// planWithState runs ModifyPlan of r with the given state and plan data (state nil for a create).
func planWithState(t *testing.T, r resource.ResourceWithModifyPlan, state, plan any) diag.Diagnostics {
	t.Helper()
	planned := stateFor(t, r, plan)
	req := resource.ModifyPlanRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw},
		Config: tfsdk.Config{Schema: planned.Schema, Raw: planned.Raw}, State: emptyState(t, r)}
	if state != nil {
		req.State = stateFor(t, r, state)
	}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(context.Background(), req, &resp)
	return resp.Diagnostics
}

// summaries lists the summaries of the diagnostics with the given severity.
func summaries(diags diag.Diagnostics, severity diag.Severity) []string {
	var out []string
	for _, d := range diags {
		if d.Severity() == severity {
			out = append(out, d.Summary())
		}
	}
	return out
}

func testCredentialData() applicationCredentialResourceData {
	return applicationCredentialResourceData{
		Id: types.StringValue("c1"), ApplicationId: types.StringValue("a1"), EnvironmentId: types.StringValue("e1"),
		Target: types.StringValue("KAFKA"), UserName: types.StringValue("u"), Password: types.StringValue("p"),
		Clusters: types.StringNull(), Description: types.StringNull(), AuthProvider: types.StringNull(),
	}
}

// A change Platform Manager cannot make gives a warning, not a replacement, and only when the planned
// value is known.
func TestCredentialPlanWarnsAboutRefusedChanges(t *testing.T) {
	r := &applicationCredentialResource{}
	for name, tc := range map[string]struct {
		change func(*applicationCredentialResourceData)
		want   []string
	}{
		"no change":                {func(*applicationCredentialResourceData) {}, nil},
		"target":                   {func(d *applicationCredentialResourceData) { d.Target = types.StringValue("SCHEMA_REGISTRY") }, []string{"target cannot be changed"}},
		"environment":              {func(d *applicationCredentialResourceData) { d.EnvironmentId = types.StringValue("e2") }, []string{"environment cannot be changed"}},
		"application":              {func(d *applicationCredentialResourceData) { d.ApplicationId = types.StringValue("a2") }, []string{"application cannot be changed"}},
		"known after apply":        {func(d *applicationCredentialResourceData) { d.EnvironmentId = types.StringUnknown() }, []string{"environment is known only after apply"}},
		"target known after apply": {func(d *applicationCredentialResourceData) { d.Target = types.StringUnknown() }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			state, plan := testCredentialData(), testCredentialData()
			tc.change(&plan)
			diags := planWithState(t, r, state, plan)
			if got := summaries(diags, diag.SeverityWarning); strings.Join(got, "|") != strings.Join(tc.want, "|") || diags.HasError() {
				t.Errorf("warnings = %v, expected %v (all: %v)", got, tc.want, diags)
			}
		})
	}
	if diags := planWithState(t, r, nil, testCredentialData()); len(diags) != 0 {
		t.Errorf("create: %v, expected nothing", diags)
	}
}

func testTopicConfigData(properties map[string]string) topicConfigResourceData {
	props, _ := types.MapValueFrom(context.Background(), types.StringType, properties)
	return topicConfigResourceData{
		Partitions: types.Int64Value(1), RetentionTime: types.Int64Value(86400000), Topic: types.StringValue("t1"),
		Environment: types.StringValue("e1"), KeySchemaVersion: types.StringValue("k1"), ValueSchemaVersion: types.StringNull(),
		Id: types.StringValue("tc1"), Properties: props, Force: types.BoolValue(false),
		MaskedKeyFields: types.MapNull(maskedFieldObjectType), MaskedValueFields: types.MapNull(maskedFieldObjectType),
	}
}

func versionPM(t *testing.T, version string, calls *int) http.HandlerFunc {
	var mu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*calls++
		mu.Unlock()
		if r.URL.Path != "/info" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"version":"` + version + `"}`))
	}
}

func TestTopicConfigPlanChecks(t *testing.T) {
	for name, tc := range map[string]struct {
		version      string
		change       func(*topicConfigResourceData)
		wantWarnings []string
		wantErrors   []string
		wantCalls    int
	}{
		"no change": {"16.0.5", func(*topicConfigResourceData) {}, nil, nil, 0},
		"partitions": {"16.0.5", func(d *topicConfigResourceData) { d.Partitions = types.Int64Value(2) },
			[]string{"partitions cannot be changed"}, nil, 0},
		"topic and environment": {"16.0.5", func(d *topicConfigResourceData) {
			d.Topic, d.Environment = types.StringValue("t2"), types.StringValue("e2")
		}, []string{"topic cannot be changed", "environment cannot be changed"}, nil, 0},
		"topic known after apply": {"16.0.5", func(d *topicConfigResourceData) { d.Topic = types.StringUnknown() },
			[]string{"topic is known only after apply"}, nil, 0},
		"environment known after apply": {"16.0.5", func(d *topicConfigResourceData) { d.Environment = types.StringUnknown() },
			[]string{"environment is known only after apply"}, nil, 0},
		// Only a warning: ModifyPlan also runs for a -replace and before a destroy, which must work.
		"key schema version removed": {"16.0.5", func(d *topicConfigResourceData) { d.KeySchemaVersion = types.StringNull() },
			[]string{"key_schema_version cannot be removed"}, nil, 0},
		"key schema version changed": {"16.0.5", func(d *topicConfigResourceData) { d.KeySchemaVersion = types.StringValue("k2") },
			nil, nil, 0},
		"flush.ms on 16.0.5": {"16.0.5", func(d *topicConfigResourceData) {
			d.Properties, _ = types.MapValueFrom(context.Background(), types.StringType, map[string]string{"flush.ms": "1000"})
		}, nil, []string{"The property flush.ms needs Platform Manager 17.0.0 or later"}, 1},
		"flush.ms on master": {"16.1.0-SNAPSHOT", func(d *topicConfigResourceData) {
			d.Properties, _ = types.MapValueFrom(context.Background(), types.StringType, map[string]string{"flush.ms": "1000"})
		}, nil, nil, 1},
		"infinite retention on 15.0.11": {"15.0.11", func(d *topicConfigResourceData) { d.RetentionTime = types.Int64Value(-1) },
			nil, []string{"retention_time = -1 needs Platform Manager 17.0.0 or later"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, versionPM(t, tc.version, &calls))}}
			state, plan := testTopicConfigData(map[string]string{}), testTopicConfigData(map[string]string{})
			tc.change(&plan)
			diags := planWithState(t, r, state, plan)
			if got := summaries(diags, diag.SeverityWarning); strings.Join(got, "|") != strings.Join(tc.wantWarnings, "|") {
				t.Errorf("warnings = %v, expected %v", got, tc.wantWarnings)
			}
			if got := summaries(diags, diag.SeverityError); strings.Join(got, "|") != strings.Join(tc.wantErrors, "|") {
				t.Errorf("errors = %v, expected %v", got, tc.wantErrors)
			}
			if calls != tc.wantCalls {
				t.Errorf("calls = %d, expected %d", calls, tc.wantCalls)
			}
		})
	}
	// A flush property that the state already has is not checked again.
	calls := 0
	r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, versionPM(t, "16.0.5", &calls))}}
	kept := testTopicConfigData(map[string]string{"flush.ms": "1000"})
	if diags := planWithState(t, r, kept, kept); diags.HasError() || calls != 0 {
		t.Errorf("kept flush.ms: %v after %d calls, expected no error and no call", diags, calls)
	}
}

func testTopicData() topicResourceData {
	return topicResourceData{
		Name: types.StringValue("logs"), Description: types.StringNull(), KeyType: types.StringValue("String"),
		KeySchema: types.StringNull(), ValueType: types.StringValue("AVRO"), ValueSchema: types.StringValue("s1"),
		Owners: types.StringValue("g1"), Viewers: types.SetNull(types.StringType), RetentionPolicy: types.StringValue("delete"),
		Id: types.StringValue("t1"), Properties: types.MapValueMust(types.StringType, map[string]attr.Value{}),
		Tags: types.SetNull(types.StringType),
	}
}

// A topic change that Platform Manager refuses while topic configs exist warns only when it has some.
func TestTopicPlanWarnsOnlyWithTopicConfigs(t *testing.T) {
	for name, tc := range map[string]struct {
		configs string
		change  func(*topicResourceData)
		want    []string
	}{
		"rename with a topic config": {`[{"uid":"tc1"}]`, func(d *topicResourceData) { d.Name = types.StringValue("logs2") },
			[]string{"name cannot be changed while the topic has topic configs"}},
		"new value schema with a topic config": {`[{"uid":"tc1"}]`, func(d *topicResourceData) { d.ValueSchema = types.StringValue("s2") },
			[]string{"value_schema cannot be changed while the topic has topic configs"}},
		"rename without topic configs": {`[]`, func(d *topicResourceData) { d.Name = types.StringValue("logs2") }, nil},
		"description only":             {`[{"uid":"tc1"}]`, func(d *topicResourceData) { d.Description = types.StringValue("x") }, nil},
		"schema known after apply":     {`[{"uid":"tc1"}]`, func(d *topicResourceData) { d.ValueSchema = types.StringUnknown() }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			handler := func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/stream_configs/search/findByStream") || !strings.HasSuffix(r.URL.Query().Get("stream"), "/streams/t1") {
					t.Errorf("unexpected call %s?%s", r.URL.Path, r.URL.RawQuery)
				}
				_, _ = w.Write([]byte(`{"_embedded":{"stream_configs":` + tc.configs + `}}`))
			}
			r := &topicResource{provider: AxualProvider{client: fakePM(t, handler)}}
			state, plan := testTopicData(), testTopicData()
			tc.change(&plan)
			diags := planWithState(t, r, state, plan)
			if got := summaries(diags, diag.SeverityWarning); strings.Join(got, "|") != strings.Join(tc.want, "|") || diags.HasError() {
				t.Errorf("warnings = %v, expected %v (all: %v)", got, tc.want, diags)
			}
		})
	}
}

func TestSchemaVersionPlanWarns(t *testing.T) {
	base := schemaVersionResourceData{
		Body: types.StringValue(`{"type":"string"}`), Version: types.StringValue("1.0.0"), Description: types.StringValue("first"),
		Type: types.StringValue("AVRO"), Id: types.StringValue("v1"), SchemaId: types.StringValue("s1"),
		FullName: types.StringValue("io.a.B"), Owners: types.StringNull(),
	}
	plan := base
	plan.Description = types.StringValue("second")
	diags := planWithState(t, &schemaVersionResource{}, base, plan)
	if len(diags) != 1 || diags[0].Severity() != diag.SeverityWarning || !strings.Contains(diags[0].Detail(), "belongs to the schema") {
		t.Errorf("description change: %v, expected one warning that says it belongs to the schema", diags)
	}
	plan = base
	plan.Version = types.StringValue("2.0.0")
	if got := summaries(planWithState(t, &schemaVersionResource{}, base, plan), diag.SeverityWarning); len(got) != 1 || got[0] != "version cannot be changed" {
		t.Errorf("version change: warnings = %v", got)
	}
}

func TestRolesChange(t *testing.T) {
	ctx := context.Background()
	set := func(names ...string) types.Set {
		roles := make([]Role, 0, len(names))
		for _, n := range names {
			roles = append(roles, Role{Name: types.StringValue(n)})
		}
		s, _ := types.SetValueFrom(ctx, roleObjectType, roles)
		return s
	}
	for name, tc := range map[string]struct {
		planned, current types.Set
		want             bool
	}{
		"same roles":        {set("A", "B"), set("B", "A"), false},
		"left out":          {types.SetNull(roleObjectType), set("A"), false},
		"known after apply": {types.SetUnknown(roleObjectType), set("A"), false},
		"other roles":       {set("A"), set("A", "B"), true},
		"cleared":           {set(), set("A"), true},
		"state without":     {set("A"), types.SetNull(roleObjectType), true},
	} {
		if got := rolesChange(tc.planned, tc.current); got != tc.want {
			t.Errorf("%s: rolesChange = %v, expected %v", name, got, tc.want)
		}
	}
}

// An update that keeps the roles sends no roles: a user without TENANT_ADMIN can then change their own user.
func TestUserUpdateSendsRolesOnlyWhenTheyChange(t *testing.T) {
	ctx := context.Background()
	roles, _ := types.SetValueFrom(ctx, roleObjectType, []Role{{Name: types.StringValue("STREAM_AUTHOR")}})
	other, _ := types.SetValueFrom(ctx, roleObjectType, []Role{{Name: types.StringValue("APPLICATION_AUTHOR")}})
	user := func(phone string, roles types.Set) userResourceData {
		return userResourceData{FirstName: types.StringValue("A"), MiddleName: types.StringNull(), LastName: types.StringValue("B"),
			EmailAddress: types.StringValue("a@b.c"), PhoneNumber: types.StringValue(phone), Roles: roles, Id: types.StringValue("u1")}
	}
	for name, tc := range map[string]struct {
		planned         userResourceData
		wantRolesCall   bool
		wantRolesInBody bool
	}{
		"phone only":     {user("2", roles), false, false},
		"roles left out": {user("2", types.SetNull(roleObjectType)), false, false},
		"roles changed":  {user("1", other), true, true},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			rolesCall, rolesInBody := false, false
			handler := func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				switch {
				case r.Method == http.MethodPatch && r.URL.Path == "/users/u1/roles":
					rolesCall = true
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodPatch && r.URL.Path == "/users/u1":
					rolesInBody = strings.Contains(body, `"roles"`)
					_, _ = w.Write([]byte(`{"uid":"u1","firstName":"A","lastName":"B","emailAddress":{"email":"a@b.c"},"roles":[{"name":"STREAM_AUTHOR"}]}`))
				default:
					t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}
			r := &userResource{provider: AxualProvider{client: fakePM(t, handler)}}
			state := stateFor(t, r, user("1", roles))
			planned := stateFor(t, r, tc.planned)
			resp := resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: state}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("update: %v", resp.Diagnostics)
			}
			if rolesCall != tc.wantRolesCall || rolesInBody != tc.wantRolesInBody {
				t.Errorf("roles call = %v, roles in body = %v; expected %v, %v", rolesCall, rolesInBody, tc.wantRolesCall, tc.wantRolesInBody)
			}
		})
	}
}

func testEnvironmentData(color string) environmentResourceData {
	return environmentResourceData{
		Name: types.StringValue("dev"), ShortName: types.StringValue("dev"), Description: types.StringNull(),
		Color: types.StringValue(color), AuthorizationIssuer: types.StringValue("Auto"), Visibility: types.StringValue("Public"),
		Owners: types.StringValue("g1"), Viewers: types.SetNull(types.StringType), RetentionTime: types.Int64Null(),
		Instance: types.StringValue("i1"), Id: types.StringNull(), Partitions: types.Int64Null(),
		Properties: types.MapNull(types.StringType), Settings: types.MapNull(types.StringType),
	}
}

func TestEnvironmentColors(t *testing.T) {
	ctx := context.Background()
	r := &environmentResource{}
	for color, want := range map[string]string{"#6532cd": "", "#ff9ea0": "", "#19b9be": "", "#532cd": "Use #6532cd instead of #532cd"} {
		config := stateFor(t, r, testEnvironmentData(color))
		resp := resource.ValidateConfigResponse{}
		r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: config.Schema, Raw: config.Raw}}, &resp)
		if got := strings.Join(summaries(resp.Diagnostics, diag.SeverityWarning), "|"); got != want || resp.Diagnostics.HasError() {
			t.Errorf("%s: warnings %q, expected %q (%v)", color, got, want, resp.Diagnostics)
		}
	}
	if len(environmentColors) != 29 {
		t.Errorf("%d colors, expected the 29 of the Self-Service UI", len(environmentColors))
	}
}

// api needs Platform Manager 17.0.0, which refuses APICURIO_V2 for it.
func TestInstanceClusterRefusesApiApicurioV2(t *testing.T) {
	ctx := context.Background()
	r := &instanceClusterResource{}
	for api, wantErrors := range map[string]int{"APICURIO_V2": 1, "APICURIO_V3": 0} {
		config := stateFor(t, r, registryWith(t, "APICURIO", "", api, nil, nil))
		resp := resource.ValidateConfigResponse{}
		r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: config.Schema, Raw: config.Raw}}, &resp)
		if resp.Diagnostics.ErrorsCount() != wantErrors {
			t.Errorf("api %s: %d errors, expected %d: %v", api, resp.Diagnostics.ErrorsCount(), wantErrors, resp.Diagnostics)
		}
	}
	// APICURIO_V2 is still fine in client_endpoints.
	config := stateFor(t, r, registryWith(t, "APICURIO", "", "", nil, map[string]string{"a": "APICURIO_V2 http://a MANAGED_APPS"}))
	resp := resource.ValidateConfigResponse{}
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: config.Schema, Raw: config.Raw}}, &resp)
	if resp.Diagnostics.HasError() {
		t.Errorf("client_endpoints with APICURIO_V2: %v", resp.Diagnostics)
	}
}

// A new topic_config replaces the browse permissions, like users and groups.
func TestBrowsePermissionsTopicConfigRequiresReplace(t *testing.T) {
	var schemaResp resource.SchemaResponse
	(&topicBrowsePermissionsResource{}).Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)
	attribute, ok := schemaResp.Schema.Attributes["topic_config"].(schema.StringAttribute)
	if !ok {
		t.Fatalf("topic_config is %T", schemaResp.Schema.Attributes["topic_config"])
	}
	replaces := false
	for _, modifier := range attribute.PlanModifiers {
		replaces = replaces || strings.Contains(modifier.Description(context.Background()), "destroy and recreate")
	}
	if !replaces {
		t.Errorf("topic_config has no RequiresReplace: %v", attribute.PlanModifiers)
	}
}

// The plan of a credential has types unknown (computed); reading the plan must still work.
func TestCredentialPlanWithUnknownTypes(t *testing.T) {
	ctx := context.Background()
	r := &applicationCredentialResource{}
	state := stateFor(t, r, testCredentialData())
	changed := testCredentialData()
	changed.Target = types.StringValue("SCHEMA_REGISTRY")
	planned := stateFor(t, r, changed)
	if diags := planned.SetAttribute(ctx, path.Root("types"), types.ListUnknown(types.StringType)); diags.HasError() {
		t.Fatalf("set types unknown: %v", diags)
	}
	req := resource.ModifyPlanRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: state}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(ctx, req, &resp)
	if resp.Diagnostics.HasError() || len(summaries(resp.Diagnostics, diag.SeverityWarning)) != 1 {
		t.Errorf("diagnostics = %v, expected one warning and no error", resp.Diagnostics)
	}
}

// Update refuses a removed schema version before any request; a replace or a destroy never calls Update.
func TestTopicConfigUpdateRefusesARemovedSchemaVersion(t *testing.T) {
	ctx := context.Background()
	calls := 0
	r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	})}}
	state := stateFor(t, r, testTopicConfigData(map[string]string{}))
	removed := testTopicConfigData(map[string]string{})
	removed.KeySchemaVersion = types.StringNull()
	planned := stateFor(t, r, removed)
	resp := resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}, State: state}, &resp)
	if got := summaries(resp.Diagnostics, diag.SeverityError); len(got) != 1 || got[0] != "key_schema_version cannot be removed" || calls != 0 {
		t.Errorf("errors = %v after %d calls, expected only \"key_schema_version cannot be removed\" and no call", got, calls)
	}
}

// A left-out masked_key_fields keeps its state value in the plan, so the schema version check reads the
// configuration: removing key_schema_version (for a -replace) must not fail on masked fields of the state.
func TestTopicConfigMaskedFieldsCheckReadsTheConfig(t *testing.T) {
	ctx := context.Background()
	r := &topicConfigResource{provider: AxualProvider{}}
	masked := maskedFieldsToMap([]webclient.MaskedField{{Name: "email"}})
	state := testTopicConfigData(map[string]string{})
	state.MaskedKeyFields = masked
	for name, tc := range map[string]struct {
		configMasked types.Map
		wantErrors   []string
	}{
		"left out":   {types.MapNull(maskedFieldObjectType), nil},
		"configured": {masked, []string{"masked_key_fields needs key_schema_version"}},
	} {
		t.Run(name, func(t *testing.T) {
			plan := testTopicConfigData(map[string]string{})
			plan.KeySchemaVersion = types.StringNull()
			plan.MaskedKeyFields = masked
			config := plan
			config.MaskedKeyFields = tc.configMasked
			planned, configured := stateFor(t, r, plan), stateFor(t, r, config)
			req := resource.ModifyPlanRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw},
				Config: tfsdk.Config{Schema: configured.Schema, Raw: configured.Raw}, State: stateFor(t, r, state)}
			resp := resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(ctx, req, &resp)
			if got := summaries(resp.Diagnostics, diag.SeverityError); strings.Join(got, "|") != strings.Join(tc.wantErrors, "|") {
				t.Errorf("errors = %v, expected %v", got, tc.wantErrors)
			}
		})
	}
}

// The deployment warns in the plan and refuses in Update when configs, a definition or a SQL script is left out.
func TestDeploymentClearingWarnsInPlanAndRefusesInUpdate(t *testing.T) {
	ctx := context.Background()
	configs, _ := types.MapValueFrom(ctx, types.StringType, map[string]string{"topics": "x"})
	state := ApplicationDeploymentResourceData{Configs: configs, Definition: types.StringNull(), SqlScript: types.StringNull()}
	plan := state
	plan.Configs = types.MapNull(types.StringType)
	var planDiags, updateDiags diag.Diagnostics
	warnClearingDeployment(&plan, &state, &planDiags)
	refuseClearingDeployment(&plan, &state, &updateDiags)
	if planDiags.HasError() || len(summaries(planDiags, diag.SeverityWarning)) != 1 {
		t.Errorf("plan diagnostics = %v, expected one warning and no error", planDiags)
	}
	if got := summaries(updateDiags, diag.SeverityError); len(got) != 1 || got[0] != "Missing configs" {
		t.Errorf("update diagnostics = %v, expected the error Missing configs", updateDiags)
	}
}
