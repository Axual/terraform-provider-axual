package provider

import (
	webclient "axual-webclient"
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestMaskedFieldsMapRoundTrip(t *testing.T) {
	m := maskedFieldsToMap([]webclient.MaskedField{{Name: "zip", IsStrict: true}, {Name: "email"}})
	want := []webclient.MaskedField{{Name: "email"}, {Name: "zip", IsStrict: true}}
	if got := maskedFieldsFromMap(m); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, expected %v", got, want)
	}
	if empty := maskedFieldsToMap(nil); empty.IsNull() || len(empty.Elements()) != 0 {
		t.Errorf("no field gives %v, expected an empty map", empty)
	}
	// A strict that is not set yet counts as false.
	nullStrict := types.MapValueMust(maskedFieldObjectType, map[string]attr.Value{
		"email": types.ObjectValueMust(maskedFieldAttrTypes, map[string]attr.Value{"strict": types.BoolNull()}),
	})
	if got := maskedFieldsFromMap(nullStrict); !reflect.DeepEqual(got, []webclient.MaskedField{{Name: "email"}}) {
		t.Errorf("null strict gives %v", got)
	}
}

func TestTopicConfigMaskedFieldsKeepsSchemaFieldsOnlyWhenPriorHasThem(t *testing.T) {
	fields := []webclient.TopicConfigField{
		{Name: "name", IsMaskedEditable: true},
		{Name: "email", IsMasked: true, IsStrict: true, IsMaskedEditable: true},
		{Name: "ssn", IsMasked: true, IsStrict: true},
		{Name: "phone", IsMasked: true},
	}
	prior := maskedFieldsToMap([]webclient.MaskedField{{Name: "ssn", IsStrict: true}})
	for name, tc := range map[string]struct {
		prior types.Map
		want  []webclient.MaskedField
	}{
		"prior has ssn": {prior, []webclient.MaskedField{{Name: "email", IsStrict: true}, {Name: "ssn", IsStrict: true}}},
		"no prior":      {types.MapNull(maskedFieldObjectType), []webclient.MaskedField{{Name: "email", IsStrict: true}}},
		"unknown prior": {types.MapUnknown(maskedFieldObjectType), []webclient.MaskedField{{Name: "email", IsStrict: true}}},
		"empty prior":   {maskedFieldsToMap(nil), []webclient.MaskedField{{Name: "email", IsStrict: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := topicConfigMaskedFields(fields, tc.prior); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, expected %v", got, tc.want)
			}
		})
	}
}

func TestCheckMaskedFieldsAgainstSchema(t *testing.T) {
	schemaFields := []webclient.SchemaField{{Name: "name"}, {Name: "ssn", IsMasked: true, IsStrict: true}}
	strictProblem := []string{"Field is masked strictly on the schema"}
	for name, tc := range map[string]struct {
		planned      []webclient.MaskedField
		strict       strictCheck
		wantErrors   []string
		wantWarnings []string
	}{
		"known fields":                       {[]webclient.MaskedField{{Name: "name"}, {Name: "ssn", IsStrict: true}}, strictError, nil, nil},
		"unknown field":                      {[]webclient.MaskedField{{Name: "nmae"}}, strictWarning, []string{"Unknown field"}, nil},
		"less strict on topic config, apply": {[]webclient.MaskedField{{Name: "ssn"}}, strictError, strictProblem, nil},
		"less strict on topic config, plan":  {[]webclient.MaskedField{{Name: "ssn"}}, strictWarning, nil, strictProblem},
		"less strict on schema":              {[]webclient.MaskedField{{Name: "ssn"}}, noStrictCheck, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var diags diag.Diagnostics
			checkMaskedFieldsAgainstSchema(&diags, path.Root("fields"), tc.planned, schemaFields, tc.strict)
			if got := summaries(diags, diag.SeverityError); strings.Join(got, "|") != strings.Join(tc.wantErrors, "|") {
				t.Errorf("errors = %v, expected %v", got, tc.wantErrors)
			}
			if got := summaries(diags, diag.SeverityWarning); strings.Join(got, "|") != strings.Join(tc.wantWarnings, "|") {
				t.Errorf("warnings = %v, expected %v", got, tc.wantWarnings)
			}
		})
	}
}

func TestCheckMaskedFieldsNeedSchemaVersion(t *testing.T) {
	email := maskedFieldsToMap([]webclient.MaskedField{{Name: "email"}})
	for name, tc := range map[string]struct {
		masked    types.Map
		version   types.String
		wantError bool
	}{
		"fields and version":    {email, types.StringValue("v1"), false},
		"fields, no version":    {email, types.StringNull(), true},
		"empty map, no version": {maskedFieldsToMap(nil), types.StringNull(), false},
		"left out, no version":  {types.MapUnknown(maskedFieldObjectType), types.StringNull(), false},
		"version after apply":   {email, types.StringUnknown(), false},
	} {
		t.Run(name, func(t *testing.T) {
			var diags diag.Diagnostics
			checkMaskedFieldsNeedSchemaVersion(&diags, "masked_value_fields", tc.masked, "value_schema_version", tc.version)
			if diags.HasError() != tc.wantError {
				t.Errorf("error = %v, expected %v: %v", diags.HasError(), tc.wantError, diags)
			}
		})
	}
}

// After an upgrade from a provider without masked fields, the state has no value: the update must keep the
// fields set in Self-Service and not send an empty list.
func TestTopicConfigUpdateFillsUnknownMaskedFieldsFromPlatformManager(t *testing.T) {
	r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/stream_configs/tc1/fields" {
			t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"keyFields":[],"valueFields":[{"name":"email","isMasked":true,"isStrict":true,"isMaskedEditable":true}]}`))
	})}}
	state := testTopicConfigData(map[string]string{})
	plan := testTopicConfigData(map[string]string{})
	plan.MaskedKeyFields, plan.MaskedValueFields = types.MapUnknown(maskedFieldObjectType), types.MapUnknown(maskedFieldObjectType)
	changed, err := r.planTopicConfigMaskedFieldsUpdate(&plan, &state)
	if err != nil || changed {
		t.Fatalf("changed = %v, err = %v; expected no change and no error", changed, err)
	}
	if got := maskedFieldsFromMap(plan.MaskedValueFields); !reflect.DeepEqual(got, []webclient.MaskedField{{Name: "email", IsStrict: true}}) {
		t.Errorf("value fields = %v", got)
	}

	plan.MaskedKeyFields = types.MapUnknown(maskedFieldObjectType)
	plan.MaskedValueFields = maskedFieldsToMap(nil)
	if changed, err = r.planTopicConfigMaskedFieldsUpdate(&plan, &state); err != nil || !changed {
		t.Errorf("clearing the value fields: changed = %v, err = %v; expected a change", changed, err)
	}
}

func TestSchemaMaskedFields(t *testing.T) {
	got := schemaMaskedFields([]webclient.SchemaField{{Name: "name"}, {Name: "ssn", IsMasked: true, IsStrict: true}, {Name: "email", IsMasked: true}})
	if want := []webclient.MaskedField{{Name: "ssn", IsStrict: true}, {Name: "email"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, expected %v", got, want)
	}
}

// maskedWriteFailsPM is a Platform Manager where the topic config is stored, but storing its masked fields fails.
func maskedWriteFailsPM(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET /streams/t1":
			_, _ = w.Write([]byte(`{"uid":"t1","keyType":"STRING","valueType":"AVRO","_embedded":{"valueSchema":{"uid":"s1"}}}`))
		case "GET /schema_versions/search/findAllBySchema":
			_, _ = w.Write([]byte(`{"_embedded":{"schema_versions":[{"uid":"v1"}]}}`))
		case "GET /schemas/s1/fields":
			_, _ = w.Write([]byte(`{"fields":[{"name":"email"}]}`))
		case "POST /stream_configs", "PATCH /stream_configs/tc1":
			_, _ = w.Write([]byte(`{"uid":"tc1","partitions":1,"retentionTime":172800000,"properties":{},"_embedded":{"stream":{"uid":"t1"},"environment":{"uid":"e1"}}}`))
		case "GET /stream_configs/tc1/valueSchemaVersion":
			_, _ = w.Write([]byte(`{"uid":"v1"}`))
		case "GET /stream_configs/tc1/keySchemaVersion":
			w.WriteHeader(http.StatusNotFound)
		case "PUT /stream_configs/tc1/fields":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}
}

// A new topic config whose masked fields were not stored is saved with a warning, not an error: an error
// taints it, and the next apply deletes and creates it again.
func TestTopicConfigCreateWarnsWhenTheMaskedWriteFails(t *testing.T) {
	r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, maskedWriteFailsPM(t))}}
	config := testTopicConfigData(map[string]string{})
	config.Id, config.KeySchemaVersion, config.ValueSchemaVersion = types.StringNull(), types.StringNull(), types.StringValue("v1")
	config.MaskedValueFields = types.MapValueMust(maskedFieldObjectType, map[string]attr.Value{
		"email": types.ObjectValueMust(maskedFieldAttrTypes, map[string]attr.Value{"strict": types.BoolNull()})})
	plan := config
	plan.Id, plan.MaskedKeyFields = types.StringUnknown(), types.MapUnknown(maskedFieldObjectType)
	plan.MaskedValueFields = maskedFieldsToMap([]webclient.MaskedField{{Name: "email"}})
	configState, planState := stateFor(t, r, config), stateFor(t, r, plan)
	resp := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{
		Config: tfsdk.Config{Schema: configState.Schema, Raw: configState.Raw},
		Plan:   tfsdk.Plan{Schema: planState.Schema, Raw: planState.Raw}}, &resp)

	if resp.Diagnostics.HasError() || len(summaries(resp.Diagnostics, diag.SeverityWarning)) != 1 {
		t.Fatalf("diagnostics = %v, expected one warning and no error", resp.Diagnostics)
	}
	var got topicConfigResourceData
	resp.State.Get(context.Background(), &got)
	if got.Id.ValueString() != "tc1" || !got.MaskedValueFields.Equal(plan.MaskedValueFields) || !got.MaskedKeyFields.Equal(maskedFieldsToMap(nil)) {
		t.Errorf("state id = %v, key = %v, value = %v; expected tc1, {} and the planned value fields", got.Id, got.MaskedKeyFields, got.MaskedValueFields)
	}
}

// An update whose masked fields were not stored saves the other changes and keeps the old masked fields.
func TestTopicConfigUpdateKeepsOldMaskedFieldsWhenTheMaskedWriteFails(t *testing.T) {
	r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, maskedWriteFailsPM(t))}}
	state := testTopicConfigData(map[string]string{})
	state.KeySchemaVersion, state.ValueSchemaVersion = types.StringNull(), types.StringValue("v1")
	state.MaskedKeyFields, state.MaskedValueFields = maskedFieldsToMap(nil), maskedFieldsToMap(nil)
	plan := state
	plan.RetentionTime = types.Int64Value(172800000)
	plan.MaskedValueFields = maskedFieldsToMap([]webclient.MaskedField{{Name: "email"}})
	stateValue, planState := stateFor(t, r, state), stateFor(t, r, plan)
	resp := resource.UpdateResponse{State: stateValue}
	r.Update(context.Background(), resource.UpdateRequest{State: stateValue,
		Config: tfsdk.Config{Schema: planState.Schema, Raw: planState.Raw},
		Plan:   tfsdk.Plan{Schema: planState.Schema, Raw: planState.Raw}}, &resp)

	if !resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics = %v, expected an error", resp.Diagnostics)
	}
	var got topicConfigResourceData
	resp.State.Get(context.Background(), &got)
	if got.RetentionTime.ValueInt64() != 172800000 || len(got.MaskedValueFields.Elements()) != 0 {
		t.Errorf("state retention = %v, value fields = %v; expected the new retention and the old (empty) fields", got.RetentionTime, got.MaskedValueFields)
	}
}

// readPM is a Platform Manager with topic config tc1 that has the given value schema version ("" for none).
// A GET of its fields answers fieldsStatus.
func readPM(t *testing.T, valueSchemaVersion string, fieldsStatus int, fieldsRead *bool) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET /stream_configs/tc1":
			_, _ = w.Write([]byte(`{"uid":"tc1","partitions":1,"retentionTime":172800000,"properties":{},"_embedded":{"stream":{"uid":"t1"},"environment":{"uid":"e1"}}}`))
		case "GET /stream_configs/tc1/keySchemaVersion":
			w.WriteHeader(http.StatusNotFound)
		case "GET /stream_configs/tc1/valueSchemaVersion":
			if valueSchemaVersion == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"uid":"` + valueSchemaVersion + `"}`))
		case "GET /stream_configs/tc1/fields":
			*fieldsRead = true
			w.WriteHeader(fieldsStatus)
			if fieldsStatus == http.StatusOK {
				_, _ = w.Write([]byte(`{"keyFields":[],"valueFields":[{"name":"phone","isMasked":true,"isMaskedEditable":true}]}`))
			}
		default:
			t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}
}

// A failed read of the masked fields gives a warning and keeps the masked fields of the state, so the plan
// does not stop. A topic config without schema versions does not read its masked fields at all.
func TestTopicConfigReadOfMaskedFields(t *testing.T) {
	email := maskedFieldsToMap([]webclient.MaskedField{{Name: "email"}})
	phone := maskedFieldsToMap([]webclient.MaskedField{{Name: "phone"}})
	for name, tc := range map[string]struct {
		valueSchemaVersion string
		fieldsStatus       int
		wantRead           bool
		wantWarnings       int
		wantValueFields    types.Map
	}{
		"read":              {"v1", http.StatusOK, true, 0, phone},
		"read fails":        {"v1", http.StatusInternalServerError, true, 1, email},
		"no schema version": {"", http.StatusInternalServerError, false, 0, maskedFieldsToMap(nil)},
	} {
		t.Run(name, func(t *testing.T) {
			fieldsRead := false
			r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, readPM(t, tc.valueSchemaVersion, tc.fieldsStatus, &fieldsRead))}}
			state := testTopicConfigData(map[string]string{})
			state.KeySchemaVersion, state.ValueSchemaVersion = types.StringNull(), types.StringValue("v1")
			state.MaskedKeyFields, state.MaskedValueFields = maskedFieldsToMap(nil), email
			stateValue := stateFor(t, r, state)
			resp := resource.ReadResponse{State: stateValue}
			r.Read(context.Background(), resource.ReadRequest{State: stateValue}, &resp)

			if resp.Diagnostics.HasError() || len(summaries(resp.Diagnostics, diag.SeverityWarning)) != tc.wantWarnings {
				t.Fatalf("diagnostics = %v, expected %d warnings and no error", resp.Diagnostics, tc.wantWarnings)
			}
			if fieldsRead != tc.wantRead {
				t.Errorf("fields read = %v, expected %v", fieldsRead, tc.wantRead)
			}
			var got topicConfigResourceData
			resp.State.Get(context.Background(), &got)
			if !got.MaskedValueFields.Equal(tc.wantValueFields) {
				t.Errorf("value fields = %v, expected %v", got.MaskedValueFields, tc.wantValueFields)
			}
		})
	}
}

// An exported topic config leaves empty masked fields out, so fields masked later in Self-Service are kept.
func TestDropEmptyMaskedFields(t *testing.T) {
	r := &topicConfigResource{}
	data := testTopicConfigData(map[string]string{})
	data.MaskedKeyFields = maskedFieldsToMap(nil)
	data.MaskedValueFields = maskedFieldsToMap([]webclient.MaskedField{{Name: "email"}})
	state := stateFor(t, r, data)
	if diags := dropEmptyMaskedFields(context.Background(), &state); diags.HasError() {
		t.Fatal(diags)
	}
	var got topicConfigResourceData
	state.Get(context.Background(), &got)
	if !got.MaskedKeyFields.IsNull() || !got.MaskedValueFields.Equal(data.MaskedValueFields) {
		t.Errorf("key = %v, value = %v; expected null and the email field", got.MaskedKeyFields, got.MaskedValueFields)
	}
}

// The plan checks new or changed fields, and skips the API when nothing changed or a value is still unknown.
func TestSchemaMaskedFieldsPlanCheck(t *testing.T) {
	email := maskedFieldsToMap([]webclient.MaskedField{{Name: "email"}})
	typo := maskedFieldsToMap([]webclient.MaskedField{{Name: "emial"}})
	unknownStrict := types.MapValueMust(maskedFieldObjectType, map[string]attr.Value{
		"emial": types.ObjectValueMust(maskedFieldAttrTypes, map[string]attr.Value{"strict": types.BoolUnknown()}),
	})
	stored := &schemaMaskedFieldsResourceData{Schema: types.StringValue("s1"), Fields: typo}
	for name, tc := range map[string]struct {
		state      *schemaMaskedFieldsResourceData
		plan       schemaMaskedFieldsResourceData
		wantErrors []string
		wantCalls  int
	}{
		"new, known field": {nil, schemaMaskedFieldsResourceData{Schema: types.StringValue("s1"), Fields: email}, nil, 1},
		"new, wrong field": {nil, schemaMaskedFieldsResourceData{Schema: types.StringValue("s1"), Fields: typo}, []string{"Unknown field"}, 1},
		"changed":          {stored, schemaMaskedFieldsResourceData{Schema: types.StringValue("s1"), Fields: email}, nil, 1},
		"unchanged":        {stored, *stored, nil, 0},
		"no fields":        {nil, schemaMaskedFieldsResourceData{Schema: types.StringValue("s1"), Fields: maskedFieldsToMap(nil)}, nil, 0},
		"schema unknown":   {nil, schemaMaskedFieldsResourceData{Schema: types.StringUnknown(), Fields: typo}, nil, 0},
		"strict unknown":   {nil, schemaMaskedFieldsResourceData{Schema: types.StringValue("s1"), Fields: unknownStrict}, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			r := &schemaMaskedFieldsResource{provider: AxualProvider{client: fakePM(t, func(w http.ResponseWriter, req *http.Request) {
				calls++
				if req.Method != http.MethodGet || req.URL.Path != "/schemas/s1/fields" {
					t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
				}
				_, _ = w.Write([]byte(`{"fields":[{"name":"email","isMasked":false,"isStrict":false}]}`))
			})}}
			state := emptyState(t, r)
			if tc.state != nil {
				state = stateFor(t, r, tc.state)
			}
			planned := stateFor(t, r, tc.plan)
			resp := resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}}
			r.ModifyPlan(context.Background(), resource.ModifyPlanRequest{State: state, Plan: resp.Plan}, &resp)
			if got := summaries(resp.Diagnostics, diag.SeverityError); strings.Join(got, "|") != strings.Join(tc.wantErrors, "|") {
				t.Errorf("errors = %v, expected %v", got, tc.wantErrors)
			}
			if calls != tc.wantCalls {
				t.Errorf("API calls = %d, expected %d", calls, tc.wantCalls)
			}
		})
	}
}

func TestMaskedFieldsToCheck(t *testing.T) {
	email := maskedFieldsToMap([]webclient.MaskedField{{Name: "email"}})
	phone := maskedFieldsToMap([]webclient.MaskedField{{Name: "phone"}})
	known, unknown := types.StringValue("v1"), types.StringUnknown()
	for name, tc := range map[string]struct {
		configured, current types.Map
		schemaVersion       types.String
		want                bool
	}{
		"new":                    {email, types.MapNull(maskedFieldObjectType), known, true},
		"changed":                {email, phone, known, true},
		"unchanged":              {email, email, known, false},
		"left out":               {types.MapNull(maskedFieldObjectType), phone, known, false},
		"empty":                  {maskedFieldsToMap(nil), phone, known, false},
		"schema version unknown": {email, phone, unknown, false},
		"no state":               {email, types.Map{}, known, true},
	} {
		if got := maskedFieldsToCheck(tc.configured, tc.current, tc.schemaVersion); got != tc.want {
			t.Errorf("%s: got %v, expected %v", name, got, tc.want)
		}
	}
}

// maskingSchemaFields is the answer of GET /schemas/s1/fields: "ssn" is masked strictly by the schema.
const maskingSchemaFields = `{"fields":[{"name":"email"},{"name":"ssn","isMasked":true,"isStrict":true}]}`

// The plan checks the masked fields of a topic config against the schema of their schema version, not of the
// topic. A topic config that is less strict than the schema gets a warning: the same apply may change the schema
// first.
func TestTopicConfigPlanCheckOfMaskedFields(t *testing.T) {
	strictProblem := []string{"Field is masked strictly on the schema"}
	for name, tc := range map[string]struct {
		fields        []webclient.MaskedField
		schemaVersion types.String
		wantErrors    []string
		wantWarnings  []string
		wantCalls     int
	}{
		"wrong name":                  {[]webclient.MaskedField{{Name: "emial"}}, types.StringValue("v1"), []string{"Unknown field"}, nil, 2},
		"less strict than the schema": {[]webclient.MaskedField{{Name: "ssn"}}, types.StringValue("v1"), nil, strictProblem, 2},
		"strict like the schema":      {[]webclient.MaskedField{{Name: "ssn", IsStrict: true}}, types.StringValue("v1"), nil, nil, 2},
		"schema version unknown":      {[]webclient.MaskedField{{Name: "emial"}}, types.StringUnknown(), nil, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, func(w http.ResponseWriter, req *http.Request) {
				calls++
				switch req.Method + " " + req.URL.Path {
				case "GET /schema_versions/v1":
					_, _ = w.Write([]byte(`{"uid":"v1","schema":{"id":"s1"}}`))
				case "GET /schemas/s1/fields":
					_, _ = w.Write([]byte(maskingSchemaFields))
				default:
					t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
				}
			})}}
			plan := testTopicConfigData(map[string]string{})
			plan.Id, plan.KeySchemaVersion, plan.ValueSchemaVersion = types.StringUnknown(), types.StringNull(), tc.schemaVersion
			plan.MaskedValueFields = maskedFieldsToMap(tc.fields)
			planned := stateFor(t, r, plan)
			req := resource.ModifyPlanRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw},
				Config: tfsdk.Config{Schema: planned.Schema, Raw: planned.Raw}, State: emptyState(t, r)}
			resp := resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(context.Background(), req, &resp)
			if got := summaries(resp.Diagnostics, diag.SeverityError); strings.Join(got, "|") != strings.Join(tc.wantErrors, "|") {
				t.Errorf("errors = %v, expected %v", got, tc.wantErrors)
			}
			if got := summaries(resp.Diagnostics, diag.SeverityWarning); strings.Join(got, "|") != strings.Join(tc.wantWarnings, "|") {
				t.Errorf("warnings = %v, expected %v", got, tc.wantWarnings)
			}
			if calls != tc.wantCalls {
				t.Errorf("API calls = %d, expected %d", calls, tc.wantCalls)
			}
		})
	}
}

// When the schema version is only known at apply, the plan does not check the masked fields. The apply checks
// them before it changes anything: a wrong name and a less strict field fail, and nothing is written.
func TestTopicConfigUpdateChecksMaskedFieldsBeforeWriting(t *testing.T) {
	for name, tc := range map[string]struct {
		fields    []webclient.MaskedField
		wantError string
	}{
		"wrong name":                  {[]webclient.MaskedField{{Name: "emial"}}, "Unknown field"},
		"less strict than the schema": {[]webclient.MaskedField{{Name: "ssn"}}, "Field is masked strictly on the schema"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &topicConfigResource{provider: AxualProvider{client: fakePM(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.Path {
				case "GET /streams/t1":
					_, _ = w.Write([]byte(`{"uid":"t1","keyType":"STRING","valueType":"AVRO","_embedded":{"valueSchema":{"uid":"s1"}}}`))
				case "GET /schema_versions/search/findAllBySchema":
					_, _ = w.Write([]byte(`{"_embedded":{"schema_versions":[{"uid":"v1"}]}}`))
				case "GET /schemas/s1/fields":
					_, _ = w.Write([]byte(maskingSchemaFields))
				default:
					t.Errorf("unexpected %s %s: nothing may be written", req.Method, req.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
				}
			})}}
			state := testTopicConfigData(map[string]string{})
			state.KeySchemaVersion, state.ValueSchemaVersion = types.StringNull(), types.StringValue("v1")
			state.MaskedKeyFields, state.MaskedValueFields = maskedFieldsToMap(nil), maskedFieldsToMap(nil)
			plan := state
			plan.MaskedValueFields = maskedFieldsToMap(tc.fields)
			stateValue, planState := stateFor(t, r, state), stateFor(t, r, plan)
			resp := resource.UpdateResponse{State: stateValue}
			r.Update(context.Background(), resource.UpdateRequest{State: stateValue,
				Config: tfsdk.Config{Schema: planState.Schema, Raw: planState.Raw},
				Plan:   tfsdk.Plan{Schema: planState.Schema, Raw: planState.Raw}}, &resp)
			if got := summaries(resp.Diagnostics, diag.SeverityError); strings.Join(got, "|") != tc.wantError {
				t.Errorf("errors = %v, expected %q", got, tc.wantError)
			}
		})
	}
}

// A wrong name in axual_schema_masked_fields fails at apply when the plan could not check it, before anything is
// written.
func TestSchemaMaskedFieldsCreateChecksNamesBeforeWriting(t *testing.T) {
	r := &schemaMaskedFieldsResource{provider: AxualProvider{client: fakePM(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method+" "+req.URL.Path != "GET /schemas/s1/fields" {
			t.Errorf("unexpected %s %s: nothing may be written", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(maskingSchemaFields))
	})}}
	planned := stateFor(t, r, schemaMaskedFieldsResourceData{Schema: types.StringValue("s1"),
		Fields: maskedFieldsToMap([]webclient.MaskedField{{Name: "emial"}})})
	resp := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan{Schema: planned.Schema, Raw: planned.Raw}}, &resp)
	if got := summaries(resp.Diagnostics, diag.SeverityError); strings.Join(got, "|") != "Unknown field" {
		t.Errorf("errors = %v, expected Unknown field", got)
	}
}
