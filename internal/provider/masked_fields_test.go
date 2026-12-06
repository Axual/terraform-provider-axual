package provider

import (
	webclient "axual-webclient"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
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
	for name, tc := range map[string]struct {
		planned     []webclient.MaskedField
		checkStrict bool
		want        []string
	}{
		"known fields":                {[]webclient.MaskedField{{Name: "name"}, {Name: "ssn", IsStrict: true}}, true, nil},
		"unknown field":               {[]webclient.MaskedField{{Name: "nmae"}}, true, []string{"Unknown field"}},
		"less strict on topic config": {[]webclient.MaskedField{{Name: "ssn"}}, true, []string{"Field is masked strictly on the schema"}},
		"less strict on schema":       {[]webclient.MaskedField{{Name: "ssn"}}, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var diags diag.Diagnostics
			checkMaskedFieldsAgainstSchema(&diags, path.Root("fields"), tc.planned, schemaFields, tc.checkStrict)
			if got := summaries(diags, diag.SeverityError); strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("errors = %v, expected %v", got, tc.want)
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
