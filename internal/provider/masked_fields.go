package provider

import (
	webclient "axual-webclient"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// maskedFieldStrictDescription says what strict means; Platform Manager applies it when a topic is browsed.
const maskedFieldStrictDescription = "When `true`, the field stays masked when a user asks to see the data unmasked and the environment " +
	"enforces data masking (`enforceDataMasking` in the `settings` of `axual_environment`). Defaults to `false`."

var maskedFieldAttrTypes = map[string]attr.Type{"strict": types.BoolType}

var maskedFieldObjectType = types.ObjectType{AttrTypes: maskedFieldAttrTypes}

// maskedFieldsNestedObject is the value of a masked fields map: the key is the field name.
func maskedFieldsNestedObject() schema.NestedAttributeObject {
	return schema.NestedAttributeObject{
		Attributes: map[string]schema.Attribute{
			"strict": schema.BoolAttribute{
				MarkdownDescription: maskedFieldStrictDescription,
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
		},
	}
}

// maskedFieldsFromMap turns a masked fields map into the list Platform Manager takes, sorted by name.
func maskedFieldsFromMap(m types.Map) []webclient.MaskedField {
	fields := []webclient.MaskedField{}
	for name, value := range m.Elements() {
		strict := false
		if obj, ok := value.(types.Object); ok {
			if b, ok := obj.Attributes()["strict"].(types.Bool); ok {
				strict = b.ValueBool()
			}
		}
		fields = append(fields, webclient.MaskedField{Name: name, IsStrict: strict})
	}
	slices.SortFunc(fields, func(a, b webclient.MaskedField) int { return strings.Compare(a.Name, b.Name) })
	return fields
}

// maskedFieldsToMap turns masked fields into a map value. No field gives an empty map, not null.
func maskedFieldsToMap(fields []webclient.MaskedField) types.Map {
	elements := map[string]attr.Value{}
	for _, f := range fields {
		elements[f.Name] = types.ObjectValueMust(maskedFieldAttrTypes, map[string]attr.Value{"strict": types.BoolValue(f.IsStrict)})
	}
	return types.MapValueMust(maskedFieldObjectType, elements)
}

// knownMap reports whether m is known and not null.
func knownMap(m types.Map) bool {
	return !m.IsNull() && !m.IsUnknown()
}

// fullyKnownMap reports whether m is known and not null, and no field in it has an unknown value.
func fullyKnownMap(m types.Map) bool {
	if !knownMap(m) {
		return false
	}
	for _, e := range m.Elements() {
		o, ok := e.(types.Object)
		if !ok || o.IsUnknown() {
			return false
		}
		for _, a := range o.Attributes() {
			if a.IsUnknown() {
				return false
			}
		}
	}
	return true
}

// strictCheck says how checkMaskedFieldsAgainstSchema reports a field that the schema masks strictly but the
// plan does not (Platform Manager refuses that for a topic config).
type strictCheck int

const (
	// noStrictCheck: the masked fields of the schema itself.
	noStrictCheck strictCheck = iota
	// strictWarning: in the plan, the same apply may first make the schema less strict (depends_on).
	strictWarning
	// strictError: at apply, the schema is as Platform Manager has it now.
	strictError
)

// checkMaskedFieldsAgainstSchema returns an error for each planned field that is not a field of the schema
// (Platform Manager stores any name, so a typo would mask nothing), and reports each field that the schema masks
// strictly but the plan does not, as strict says.
func checkMaskedFieldsAgainstSchema(diags *diag.Diagnostics, attribute path.Path, planned []webclient.MaskedField,
	schemaFields []webclient.SchemaField, strict strictCheck) {
	known := map[string]webclient.SchemaField{}
	var names []string
	for _, f := range schemaFields {
		known[f.Name] = f
		names = append(names, f.Name)
	}
	slices.Sort(names)
	for _, f := range planned {
		schemaField, ok := known[f.Name]
		if !ok {
			diags.AddAttributeError(attribute.AtMapKey(f.Name), "Unknown field",
				fmt.Sprintf("%q is not a field of any version of the schema. The fields are: %s. "+
					"If a new axual_schema_version adds it, refer to that version, so Terraform uploads it first.", f.Name, strings.Join(names, ", ")))
			continue
		}
		if !schemaField.IsMasked || !schemaField.IsStrict || f.IsStrict {
			continue
		}
		switch strict {
		case strictWarning:
			diags.AddAttributeWarning(attribute.AtMapKey(f.Name), "Field is masked strictly on the schema",
				fmt.Sprintf("The schema masks %q strictly now, and a topic config cannot make it less strict, so the apply fails. "+
					"If this apply also makes the schema mask it less strictly, the apply works when the topic config has "+
					"depends_on = [axual_schema_masked_fields.<name>].", f.Name))
		case strictError:
			diags.AddAttributeError(attribute.AtMapKey(f.Name), "Field is masked strictly on the schema",
				fmt.Sprintf("The schema masks %q strictly, so a topic config cannot make it less strict. Set strict = true, or remove the field. "+
					"If this apply also makes the schema mask it less strictly, add depends_on = [axual_schema_masked_fields.<name>] to the topic config.", f.Name))
		}
	}
}
