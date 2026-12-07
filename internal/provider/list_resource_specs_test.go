package provider

import (
	webclient "axual-webclient"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/list"
	listschema "github.com/hashicorp/terraform-plugin-framework/list/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// fakeAPI answers GET path (without query) with a status and body.
func fakeAPI(t *testing.T, routes map[string]struct {
	status int
	body   string
}) *webclient.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(route.status)
		_, _ = w.Write([]byte(route.body))
	}))
	t.Cleanup(srv.Close)
	return &webclient.Client{HTTPClient: srv.Client(), ApiURL: srv.URL}
}

func TestResolveEnvironmentExactName(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/environments/dev": {http.StatusBadRequest, `{"detail":"not an id"}`},
		// An API that matches part of the value returns dev2 too.
		"/environments/search/findByShortName": {http.StatusOK, `{"_embedded":{"environments":[{"uid":"a","shortName":"dev","name":"Development"},{"uid":"b","shortName":"dev2","name":"Dev 2"}]}}`},
		"/environments/search/findByName":      {http.StatusOK, `{"_embedded":{"environments":[]}}`},
	})
	if id, err := resolveEnvironment(c, "dev"); err != nil || id != "a" {
		t.Errorf("got %q, %v; want a", id, err)
	}
}

func TestResolveGroupExactName(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/groups/search/findByName": {http.StatusOK, `{"_embedded":{"groups":[{"uid":"x","name":"Team A"}]}}`},
	})
	if _, err := resolveGroup(c, "Team"); err == nil || !strings.Contains(err.Error(), `no group "Team" found`) {
		t.Errorf("a partial name must not match: got %v", err)
	}
	if id, err := resolveGroup(c, "Team A"); err != nil || id != "x" {
		t.Errorf("got %q, %v; want x", id, err)
	}
}

func TestResolveGroupKeepsRealErrors(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/groups/Team": {http.StatusInternalServerError, `{"detail":"boom"}`},
	})
	if _, err := resolveGroup(c, "Team"); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("a 500 must be returned, not hidden as 'not found': got %v", err)
	}
}

// A name with `%` is not a valid URL path. Trying it as an ID must give "not found", not a URL error.
func TestResolversEscapeTheValue(t *testing.T) {
	c := fakeAPI(t, nil)
	for name, resolve := range map[string]func(*webclient.Client, string) (string, error){
		"group": resolveGroup, "topic": resolveTopic, "environment": resolveEnvironment, "application": resolveApplication,
	} {
		if _, err := resolve(c, "Team 50%"); err != nil && strings.Contains(err.Error(), "invalid URL escape") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// An application is found by its short name or by its exact name.
func TestResolveApplicationByShortOrFullName(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/applications/search/findByShortName": {http.StatusOK, `{"uid":"a","shortName":"orders","name":"Orders service"}`},
		"/applications/search/findByName":      {http.StatusOK, `{"uid":"a","shortName":"orders","name":"Orders service"}`},
	})
	for _, v := range []string{"orders", "Orders service"} {
		if id, err := resolveApplication(c, v); err != nil || id != "a" {
			t.Errorf("%q: got %q, %v; want a", v, id, err)
		}
	}
	if _, err := resolveApplication(c, "Orders"); err == nil || !strings.Contains(err.Error(), `no application "Orders" found`) {
		t.Errorf("a name in another case must not match: got %v", err)
	}
}

// The filters with a fixed set of values refuse others at plan time, in any case.
func TestListFilterValues(t *testing.T) {
	ctx := context.Background()
	schemaOf := func(typeName string) listschema.Schema {
		for _, s := range listSpecs() {
			if s.typeName == typeName {
				var resp list.ListResourceSchemaResponse
				newListResource(AxualProvider{}, s).ListResourceConfigSchema(ctx, list.ListResourceSchemaRequest{}, &resp)
				return resp.Schema
			}
		}
		t.Fatalf("no list resource %s", typeName)
		return listschema.Schema{}
	}
	valid := func(s listschema.Schema, attr, value string) bool {
		var diags diag.Diagnostics
		for _, v := range s.Attributes[attr].(listschema.StringAttribute).Validators {
			resp := validator.StringResponse{}
			v.ValidateString(ctx, validator.StringRequest{Path: path.Root(attr), ConfigValue: types.StringValue(value)}, &resp)
			diags.Append(resp.Diagnostics...)
		}
		return !diags.HasError()
	}
	apps := schemaOf("axual_application")
	for value, want := range map[string]bool{"Ksml": true, "flink_sql": true, "Custom": true, "Flink": false, "KSQL": false} {
		if got := valid(apps, "application_type", value); got != want {
			t.Errorf("application_type %q valid = %v, expected %v", value, got, want)
		}
	}
	grants := schemaOf("axual_application_access_grant")
	if !valid(grants, "access_type", "producer") || valid(grants, "access_type", "READ") || !valid(grants, "status", "revoked") {
		t.Error("access_type and status must accept their values in any case and refuse others")
	}
}

// Without a status filter, revoked and cancelled grants are left out; a status filter or an
// approval list asks for exactly that status.
func TestGrantListStatuses(t *testing.T) {
	var got []string
	c := &webclient.Client{ApiURL: ""}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()["statuses"]
		_, _ = w.Write([]byte(`{"_embedded":{"application_access_grants":[]},"page":{"totalPages":1}}`))
	}))
	t.Cleanup(srv.Close)
	c.HTTPClient, c.ApiURL = srv.Client(), srv.URL
	ctx := context.Background()
	tests := []struct {
		filters map[string]string
		status  string
		want    string
	}{
		{map[string]string{}, "", "PENDING,APPROVED,REJECTED"},
		{map[string]string{"status": "revoked"}, "", "REVOKED"},
		{map[string]string{}, "APPROVED", "APPROVED"},
	}
	for _, test := range tests {
		if _, err := findGrants(ctx, c, test.filters, test.status, false); err != nil || strings.Join(got, ",") != test.want {
			t.Errorf("filters %v, status %q: sent statuses %v (err %v), expected %s", test.filters, test.status, got, err, test.want)
		}
	}
}

// An exported deployment gets autostart = false, so an axual_application_deployment_state decides
// whether it runs and an update leaves a stopped deployment stopped.
func TestExportedDeploymentHasAutostartFalse(t *testing.T) {
	ctx := context.Background()
	for _, spec := range listSpecs() {
		if spec.typeName != "axual_application_deployment" {
			continue
		}
		r := spec.newResource(AxualProvider{})
		state := stateFor(t, r, &ApplicationDeploymentResourceData{
			Id: types.StringValue("d1"), Autostart: types.BoolValue(true), Configs: types.MapNull(types.StringType),
			SecretConfigsWo: types.MapNull(types.StringType), SecretConfigKeys: types.SetNull(types.StringType),
		})
		if spec.adjust == nil {
			t.Fatal("the deployment list resource does not adjust autostart")
		}
		if diags := spec.adjust(ctx, &state); diags.HasError() {
			t.Fatalf("adjust: %v", diags)
		}
		var autostart types.Bool
		state.GetAttribute(ctx, path.Root("autostart"), &autostart)
		if autostart.ValueBool() {
			t.Error("autostart = true, expected false")
		}
	}
}

// A topic configuration whose permissions the user may not manage (403) is marked forbidden, so List
// leaves it out with a warning; the others are still listed.
func TestBrowsePermissionsListSkipsForbidden(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/environments/env1":                       {http.StatusOK, `{"uid":"env1","name":"Dev","shortName":"dev"}`},
		"/stream_configs/search/findByEnvironment": {http.StatusOK, `{"_embedded":{"stream_configs":[{"uid":"tc1"},{"uid":"tc2"}]}}`},
		"/stream_configs/tc1/permissions":          {http.StatusForbidden, `{"detail":"Access Denied"}`},
		"/stream_configs/tc2/permissions":          {http.StatusOK, `[{"uid":"u1","type":"USER"}]`},
	})
	found, err := findTopicBrowsePermissions(context.Background(), c, map[string]string{"environment": "env1"})
	if err != nil || len(found) != 2 || found[0].id != "tc1" || !found[0].forbidden || found[1].id != "tc2" || found[1].forbidden {
		t.Errorf("found %+v, %v; expected tc1 forbidden and tc2", found, err)
	}
}

// The skip warning names the state that cannot be configured.
func TestDeploymentStateSkipReason(t *testing.T) {
	r := &applicationDeploymentStateResource{}
	state := stateFor(t, r, &applicationDeploymentStateResourceData{
		Id: types.StringValue("d1"), ApplicationDeployment: types.StringValue("d1"),
		State: types.StringValue("FAILED"), CurrentState: types.StringValue("Running"),
	})
	if got := deploymentStateSkipReason(context.Background(), state); !strings.Contains(got, "its state is FAILED") {
		t.Errorf("reason = %q, expected it to name the FAILED state", got)
	}
}

// A short name is unique, so an exact short name wins over another environment's or application's name.
func TestResolveShortNameWins(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/environments/search/findByShortName": {http.StatusOK, `{"_embedded":{"environments":[{"uid":"a","shortName":"dev","name":"Development"}]}}`},
		"/environments/search/findByName":      {http.StatusOK, `{"_embedded":{"environments":[{"uid":"b","shortName":"dev2","name":"dev"}]}}`},
		"/applications/search/findByShortName": {http.StatusOK, `{"uid":"x","shortName":"orders","name":"Orders"}`},
		"/applications/search/findByName":      {http.StatusOK, `{"uid":"y","shortName":"orders2","name":"orders"}`},
	})
	if id, err := resolveEnvironment(c, "dev"); err != nil || id != "a" {
		t.Errorf("environment: got %q, %v; want a", id, err)
	}
	if id, err := resolveApplication(c, "orders"); err != nil || id != "x" {
		t.Errorf("application: got %q, %v; want x", id, err)
	}
}

// The schema filter is exact, also in case; the API search ignores case.
func TestSchemaFilterIsExact(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/schema_versions/search/findBySchemaNameAndTenant": {http.StatusOK, `{"_embedded":{"schema_versions":[` +
			`{"uid":"v1","version":"1.0.0","_embedded":{"schema":{"name":"io.axual.Person"}}},` +
			`{"uid":"v2","version":"1.0.0","_embedded":{"schema":{"name":"io.axual.person"}}}]}}`},
	})
	found, err := findSchemaVersions(context.Background(), c, map[string]string{"schema": "io.axual.Person"})
	if err != nil || len(found) != 1 || found[0].id != "v1" {
		t.Errorf("found %v, %v; expected only v1", found, err)
	}
}

// Only schemas with a masked field are listed; a schema the user may not read is marked forbidden.
func TestSchemaMaskedFieldsList(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/schemas":           {http.StatusOK, `{"_embedded":{"schemas":[{"uid":"s1","name":"io.axual.A"},{"uid":"s2","name":"io.axual.B"},{"uid":"s3","name":"io.axual.C"}]}}`},
		"/schemas/s1/fields": {http.StatusOK, `{"fields":[{"name":"email","isMasked":true,"isStrict":true},{"name":"id","isMasked":false}]}`},
		"/schemas/s2/fields": {http.StatusOK, `{"fields":[{"name":"id","isMasked":false}]}`},
		"/schemas/s3/fields": {http.StatusForbidden, `{"detail":"Access Denied"}`},
	})
	found, err := findSchemaMaskedFields(context.Background(), c, map[string]string{})
	if err != nil || len(found) != 2 || found[0].id != "s1" || found[0].forbidden || found[0].displayName != "io.axual.A" ||
		found[1].id != "s3" || !found[1].forbidden {
		t.Errorf("found %+v, %v; expected s1, and s3 forbidden", found, err)
	}
}

// The schema filter of the masked fields list is exact, also in case; the API search ignores case.
func TestSchemaMaskedFieldsFilterIsExact(t *testing.T) {
	c := fakeAPI(t, map[string]struct {
		status int
		body   string
	}{
		"/schemas/search/findByName": {http.StatusOK, `{"_embedded":{"schemas":[{"uid":"s1","name":"io.axual.Person"},{"uid":"s2","name":"io.axual.person"}]}}`},
		"/schemas/s1/fields":         {http.StatusOK, `{"fields":[{"name":"email","isMasked":true}]}`},
		"/schemas/s2/fields":         {http.StatusOK, `{"fields":[{"name":"email","isMasked":true}]}`},
	})
	found, err := findSchemaMaskedFields(context.Background(), c, map[string]string{"schema": "io.axual.Person"})
	if err != nil || len(found) != 1 || found[0].id != "s1" {
		t.Errorf("found %+v, %v; expected only s1", found, err)
	}
}
