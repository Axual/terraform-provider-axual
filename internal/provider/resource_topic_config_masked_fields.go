package provider

import (
	webclient "axual-webclient"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// topicConfigMaskedFieldsAttribute is masked_key_fields or masked_value_fields. Left out of the
// configuration, it keeps the fields set in Self-Service.
func topicConfigMaskedFieldsAttribute(side, schemaVersionAttribute string) schema.MapNestedAttribute {
	return schema.MapNestedAttribute{
		MarkdownDescription: fmt.Sprintf("Fields of the %s to mask when a user browses the topic in this environment. The map key is the field name, "+
			"as Self-Service shows it. Each name must be a field of a version of the schema, so `%s` must be set. "+
			"Fields that the schema masks (`axual_schema_masked_fields`) are masked anyway and do not need to be listed. "+
			"Set `{}` to mask no field on the topic config. Left out, the provider keeps the masked fields set in Self-Service. "+
			"Masking changes only what browsing shows, not the data in Kafka.", side, schemaVersionAttribute),
		Optional:     true,
		Computed:     true,
		NestedObject: maskedFieldsNestedObject(),
		PlanModifiers: []planmodifier.Map{
			mapplanmodifier.UseStateForUnknown(),
		},
	}
}

// checkMaskedFieldsNeedSchemaVersion refuses masked fields on a side that has no schema version: Platform
// Manager would store them but never show or apply them.
func checkMaskedFieldsNeedSchemaVersion(diags *diag.Diagnostics, attribute string, masked types.Map, schemaVersionAttribute string, schemaVersion types.String) {
	if !knownMap(masked) || len(masked.Elements()) == 0 || !schemaVersion.IsNull() {
		return
	}
	diags.AddAttributeError(path.Root(attribute), fmt.Sprintf("%s needs %s", attribute, schemaVersionAttribute),
		fmt.Sprintf("Masked fields are fields of a schema. Set %s, or remove %s.", schemaVersionAttribute, attribute))
}

// topicConfigMaskedFields picks the fields that the topic config masks from the answer of GET
// /stream_configs/{id}/fields. A field that the schema masks shows as masked and not editable, also when the
// topic config masks it too, so such a field is kept only when prior has it.
func topicConfigMaskedFields(fields []webclient.TopicConfigField, prior types.Map) []webclient.MaskedField {
	var out []webclient.MaskedField
	for _, f := range fields {
		if !f.IsMasked {
			continue
		}
		if !f.IsMaskedEditable {
			if !knownMap(prior) {
				continue
			}
			if _, ok := prior.Elements()[f.Name]; !ok {
				continue
			}
		}
		out = append(out, webclient.MaskedField{Name: f.Name, IsStrict: f.IsStrict})
	}
	return out
}

// readTopicConfigMaskedFields sets masked_key_fields and masked_value_fields from Platform Manager. prior
// holds the values before the read: the plan after a change, or the state.
func (r *topicConfigResource) readTopicConfigMaskedFields(data *topicConfigResourceData, priorKey, priorValue types.Map) error {
	fields, err := r.provider.client.GetTopicConfigFields(data.Id.ValueString())
	if err != nil {
		return fmt.Errorf("reading the masked fields failed: %w", err)
	}
	data.MaskedKeyFields = maskedFieldsToMap(topicConfigMaskedFields(fields.KeyFields, priorKey))
	data.MaskedValueFields = maskedFieldsToMap(topicConfigMaskedFields(fields.ValueFields, priorValue))
	return nil
}

// checkTopicConfigMaskedFields checks the planned masked fields of one side against the fields of the schema
// of the topic, before anything is written.
func (r *topicConfigResource) checkTopicConfigMaskedFields(diags *diag.Diagnostics, attribute string, masked types.Map, schemaID string) {
	if !knownMap(masked) || len(masked.Elements()) == 0 {
		return
	}
	if schemaID == "" {
		diags.AddAttributeError(path.Root(attribute), "The topic has no schema", fmt.Sprintf("Remove %s: the topic has no schema with fields.", attribute))
		return
	}
	schemaFields, err := r.provider.client.GetSchemaFields(schemaID)
	if err != nil {
		diags.AddAttributeError(path.Root(attribute), "Reading the fields of the schema failed", err.Error())
		return
	}
	checkMaskedFieldsAgainstSchema(diags, path.Root(attribute), maskedFieldsFromMap(masked), schemaFields, true)
}

// planCheckMaskedFields checks new or changed masked fields against the fields of the schema of the topic, so a
// wrong name fails the plan and not the apply. A side is not checked while its schema version is unknown: a new
// schema version may add the field.
func (r *topicConfigResource) planCheckMaskedFields(plan topicConfigResourceData, state *topicConfigResourceData,
	configKey, configValue types.Map, diags *diag.Diagnostics) {
	var stateKey, stateValue types.Map
	if state != nil {
		stateKey, stateValue = state.MaskedKeyFields, state.MaskedValueFields
	}
	checkKey := maskedFieldsToCheck(configKey, stateKey, plan.KeySchemaVersion)
	checkValue := maskedFieldsToCheck(configValue, stateValue, plan.ValueSchemaVersion)
	if (!checkKey && !checkValue) || plan.Topic.IsUnknown() {
		return
	}
	topic, err := r.provider.client.GetTopic(plan.Topic.ValueString())
	if err != nil {
		diags.AddAttributeError(path.Root("topic"), "Reading the topic failed", err.Error())
		return
	}
	if checkKey && topic.Embedded.KeySchema.Uid != "" {
		r.checkTopicConfigMaskedFields(diags, "masked_key_fields", configKey, topic.Embedded.KeySchema.Uid)
	}
	if checkValue && topic.Embedded.ValueSchema.Uid != "" {
		r.checkTopicConfigMaskedFields(diags, "masked_value_fields", configValue, topic.Embedded.ValueSchema.Uid)
	}
}

// maskedFieldsToCheck reports whether the plan should check one side: it is set, fully known, changed, and its
// schema version is known.
func maskedFieldsToCheck(configured, current types.Map, schemaVersion types.String) bool {
	return fullyKnownMap(configured) && len(configured.Elements()) > 0 && !schemaVersion.IsUnknown() && !configured.Equal(current)
}

// writeTopicConfigMaskedFields stores the masked fields of both sides. A side that is unknown (left out of the
// configuration of a new topic config) is sent empty.
func (r *topicConfigResource) writeTopicConfigMaskedFields(id string, key, value types.Map) error {
	request := webclient.TopicConfigMaskedFieldsRequest{}
	if knownMap(key) {
		request.KeyFields = maskedFieldsFromMap(key)
	}
	if knownMap(value) {
		request.ValueFields = maskedFieldsFromMap(value)
	}
	if err := r.provider.client.SetTopicConfigMaskedFields(id, request); err != nil {
		return fmt.Errorf("storing the masked fields failed: %w", err)
	}
	return nil
}

// hasMaskedFields reports whether m is known and has at least one field.
func hasMaskedFields(m types.Map) bool {
	return knownMap(m) && len(m.Elements()) > 0
}

// planTopicConfigMaskedFieldsUpdate reports whether an update must store masked fields. A side is unknown only
// when the state has no value yet (state written by a provider version without masked fields, and no refresh):
// it is then filled from Platform Manager, so the update keeps the fields set in Self-Service.
func (r *topicConfigResource) planTopicConfigMaskedFieldsUpdate(plan, state *topicConfigResourceData) (bool, error) {
	if plan.MaskedKeyFields.IsUnknown() || plan.MaskedValueFields.IsUnknown() {
		current := *plan
		if err := r.readTopicConfigMaskedFields(&current, state.MaskedKeyFields, state.MaskedValueFields); err != nil {
			return false, err
		}
		if plan.MaskedKeyFields.IsUnknown() {
			plan.MaskedKeyFields = current.MaskedKeyFields
		}
		if plan.MaskedValueFields.IsUnknown() {
			plan.MaskedValueFields = current.MaskedValueFields
		}
		return !plan.MaskedKeyFields.Equal(current.MaskedKeyFields) || !plan.MaskedValueFields.Equal(current.MaskedValueFields), nil
	}
	return !plan.MaskedKeyFields.Equal(state.MaskedKeyFields) || !plan.MaskedValueFields.Equal(state.MaskedValueFields), nil
}
