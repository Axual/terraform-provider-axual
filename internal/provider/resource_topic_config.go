package provider

import (
	webclient "axual-webclient"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	custom_validator "axual.com/terraform-provider-axual/internal/custom-validator"
	"axual.com/terraform-provider-axual/internal/provider/utils"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &topicConfigResource{}
var _ resource.ResourceWithImportState = &topicConfigResource{}
var _ resource.ResourceWithModifyPlan = &topicConfigResource{}

// Platform Manager accepts retention_time = -1 from 16.1.0 on. Older versions set retention.ms=-1 on
// the topic and only then answer 400, so the plan refuses -1 on them.
const infiniteRetentionMajor, infiniteRetentionMinor = 16, 1

// topicConfigPropertyKeys are the keys Platform Manager accepts in properties (StreamProperties, the
// "available" ones; the same on 15.0.x and 16.0.x, and 17.0.0 adds flush.messages and flush.ms).
var topicConfigPropertyKeys = []string{
	"compression.type", "compression.gzip.level", "compression.lz4.level", "compression.zstd.level",
	"delete.retention.ms", "flush.messages", "flush.ms", "max.compaction.lag.ms", "message.timestamp.after.max.ms",
	"message.timestamp.before.max.ms", "message.timestamp.difference.max.ms", "message.timestamp.type",
	"min.cleanable.dirty.ratio", "min.compaction.lag.ms", "retention.bytes", "segment.bytes", "segment.ms",
}

func NewTopicConfigResource(provider AxualProvider) resource.Resource {
	return &topicConfigResource{
		provider: provider,
	}
}

type topicConfigResource struct {
	provider AxualProvider
}

type topicConfigResourceData struct {
	Partitions         types.Int64  `tfsdk:"partitions"`
	RetentionTime      types.Int64  `tfsdk:"retention_time"`
	Topic              types.String `tfsdk:"topic"`
	Environment        types.String `tfsdk:"environment"`
	KeySchemaVersion   types.String `tfsdk:"key_schema_version"`
	ValueSchemaVersion types.String `tfsdk:"value_schema_version"`
	Id                 types.String `tfsdk:"id"`
	Properties         types.Map    `tfsdk:"properties"`
	Force              types.Bool   `tfsdk:"force"`
	MaskedKeyFields    types.Map    `tfsdk:"masked_key_fields"`
	MaskedValueFields  types.Map    `tfsdk:"masked_value_fields"`
}

func (r *topicConfigResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_topic_config"
}

func (r *topicConfigResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "Topic Config resource. Once the Topic has been created, the next step to actually configure the topic for any environment is to configure the topic. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#configuring-a-topic-for-an-environment",

		Attributes: map[string]schema.Attribute{
			"partitions": schema.Int64Attribute{
				MarkdownDescription: "The number of partitions define how many consumer instances can be started in parallel on this topic. Between 1 and 120000. Cannot be changed in place: the plan warns. Replacing the topic config deletes the Kafka topic and its messages in that environment. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#partitions-number",
				Required:            true,
			},
			"retention_time": schema.Int64Attribute{
				MarkdownDescription: "Determine how long the messages should be available on a topic. There should be an agreed value most likely discussed in Intake session with the team supporting Axual Platform. In most cases, it is 7 days. The value is in milliseconds, from 1000 to 160704000000 (5 years). `-1` means infinite retention: messages are never deleted, so disk usage grows without limit. `-1` needs Platform Manager 17.0.0 or later; with an older one, the plan fails. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#retention-time",
				Required:            true,
				Validators: []validator.Int64{
					custom_validator.NewRetentionTimeValidator(),
				},
			},
			"topic": schema.StringAttribute{
				MarkdownDescription: "The Topic this topic configuration is associated with. Cannot be changed in place: the plan warns. Replacing the topic config deletes the Kafka topic and its messages in that environment.",
				Required:            true,
			},
			"environment": schema.StringAttribute{
				MarkdownDescription: "The environment this topic configuration is associated with. Cannot be changed in place: the plan warns. Replacing the topic config deletes the Kafka topic and its messages in that environment.",
				Required:            true,
			},
			"key_schema_version": schema.StringAttribute{
				MarkdownDescription: "The schema version this topic config supports for the key.",
				Optional:            true,
			},
			"value_schema_version": schema.StringAttribute{
				MarkdownDescription: "The schema version this topic config supports for the value.",
				Optional:            true,
			},
			// Optional+Computed: omitting properties from config keeps the previous state (no-op).
			// To remove all properties, set properties = {} explicitly.
			"properties": schema.MapAttribute{
				MarkdownDescription: "Kafka properties of the topic in this environment. Allowed keys: `compression.type`, `compression.gzip.level`, `compression.lz4.level`, `compression.zstd.level`, `delete.retention.ms`, `max.compaction.lag.ms`, `min.compaction.lag.ms`, `min.cleanable.dirty.ratio`, `message.timestamp.type`, `message.timestamp.before.max.ms`, `message.timestamp.after.max.ms`, `message.timestamp.difference.max.ms`, `retention.bytes`, `segment.bytes`, `segment.ms`, and `flush.messages` and `flush.ms` (Platform Manager 17.0.0 or later, when its setting `axual.topicmanagement.allow-topic-flush-properties` is on). See the notes on the resource page. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#supported-kafka-properties",
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				PlanModifiers: []planmodifier.Map{
					mapplanmodifier.UseStateForUnknown(),
				},
				Validators: []validator.Map{
					mapvalidator.KeysAre(stringvalidator.OneOf(topicConfigPropertyKeys...)),
				},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "topic config identifier",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"force": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Force the update of topic configuration even in case of incompatible schema changes. Defaults to false.",
			},
			"masked_key_fields":   topicConfigMaskedFieldsAttribute("key", "key_schema_version"),
			"masked_value_fields": topicConfigMaskedFieldsAttribute("value", "value_schema_version"),
		},
	}
}

// ModifyPlan refuses a new retention_time = -1 when Platform Manager is older than 16.1.0, or when its
// version cannot be read.
func (r *topicConfigResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan topicConfigResourceData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	var state *topicConfigResourceData
	if !req.State.Raw.IsNull() {
		state = &topicConfigResourceData{}
		resp.Diagnostics.Append(req.State.Get(ctx, state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if state != nil {
		if changedKnown(plan.Partitions, state.Partitions) {
			warnChangeRefused(&resp.Diagnostics, "partitions", "a topic config", "")
		}
		if changedKnown(plan.Topic, state.Topic) {
			warnChangeRefused(&resp.Diagnostics, "topic", "a topic config", "")
		} else if plan.Topic.IsUnknown() {
			warnParentMayChange(&resp.Diagnostics, "topic", "the topic config", "topic")
		}
		if changedKnown(plan.Environment, state.Environment) {
			warnChangeRefused(&resp.Diagnostics, "environment", "a topic config", "")
		} else if plan.Environment.IsUnknown() {
			warnParentMayChange(&resp.Diagnostics, "environment", "the topic config", "environment")
		}
		warnRemovedSchemaVersion(&resp.Diagnostics, "key_schema_version", plan.KeySchemaVersion, state.KeySchemaVersion)
		warnRemovedSchemaVersion(&resp.Diagnostics, "value_schema_version", plan.ValueSchemaVersion, state.ValueSchemaVersion)
	}
	// The plan keeps the state value of a left-out masked_*_fields, so check the configuration.
	var configKey, configValue types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("masked_key_fields"), &configKey)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("masked_value_fields"), &configValue)...)
	checkMaskedFieldsNeedSchemaVersion(&resp.Diagnostics, "masked_key_fields", configKey, "key_schema_version", plan.KeySchemaVersion)
	checkMaskedFieldsNeedSchemaVersion(&resp.Diagnostics, "masked_value_fields", configValue, "value_schema_version", plan.ValueSchemaVersion)
	if r.provider.client == nil || resp.Diagnostics.HasError() {
		return
	}
	r.planCheckMaskedFields(plan, state, configKey, configValue, &resp.Diagnostics)
	newInfinite := !plan.RetentionTime.IsUnknown() && plan.RetentionTime.ValueInt64() == -1 &&
		(state == nil || state.RetentionTime.ValueInt64() != -1)
	newFlush := newFlushProperties(plan.Properties, state)
	if !newInfinite && len(newFlush) == 0 {
		return
	}
	version, err := r.provider.client.GetPlatformVersion()
	if newInfinite {
		summary := fmt.Sprintf("retention_time = -1 needs Platform Manager %s or later", releaseName(infiniteRetentionMajor, infiniteRetentionMinor))
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("retention_time"), versionUnreadableSummary("retention_time = -1"),
				fmt.Sprintf("%s, and reading the version failed: %s", summary, err))
		} else if !SupportsInfiniteRetention(version) {
			resp.Diagnostics.AddAttributeError(path.Root("retention_time"), summary,
				fmt.Sprintf("This Platform Manager is %s. It would set infinite retention on the topic and then fail.", version))
		}
	}
	for _, key := range newFlush {
		requirePlatformVersion(&resp.Diagnostics, version, err, path.Root("properties").AtMapKey(key), "The property "+key,
			flushPropertiesMajor, flushPropertiesMinor, "It refuses the property, so the apply would fail.")
	}
}

// removedSchemaVersionDetail says why a schema version cannot be removed from an existing topic config.
const removedSchemaVersionDetail = "The topic uses a schema, and Platform Manager keeps the schema version of its topic config. Set `%s` " +
	"to the schema version to use. To stop using a schema, replace the topic config (terraform apply -replace=<resource address>), " +
	"or remove the topic config, change the topic, and create the topic config again."

// warnRemovedSchemaVersion warns in the plan when a schema version is removed from the configuration. It is
// a warning, not an error: ModifyPlan also runs for a -replace and before a destroy, and both work. Update
// refuses the change itself (refuseRemovedSchemaVersion), so the apply does not end in "Provider produced
// inconsistent result after apply".
func warnRemovedSchemaVersion(diags *diag.Diagnostics, attribute string, planned, current types.String) {
	if !planned.IsNull() || current.IsNull() {
		return
	}
	diags.AddAttributeWarning(path.Root(attribute), fmt.Sprintf("%s cannot be removed", attribute),
		"Unless this plan replaces the topic config, the apply will fail. "+fmt.Sprintf(removedSchemaVersionDetail, attribute))
}

// refuseRemovedSchemaVersion stops an update that removes a schema version: Platform Manager keeps it, so
// the result would not match the plan. A replacement or a destroy does not call Update.
func refuseRemovedSchemaVersion(diags *diag.Diagnostics, attribute string, planned, current types.String) {
	if !planned.IsNull() || current.IsNull() {
		return
	}
	diags.AddAttributeError(path.Root(attribute), fmt.Sprintf("%s cannot be removed", attribute),
		fmt.Sprintf(removedSchemaVersionDetail, attribute))
}

// flushPropertiesMajor and flushPropertiesMinor: Platform Manager 17.0.0 (16.1.0-SNAPSHOT builds) is the
// first to accept flush.messages and flush.ms.
const flushPropertiesMajor, flushPropertiesMinor = 16, 1

// newFlushProperties returns the flush properties that the plan adds or changes.
func newFlushProperties(planned types.Map, current *topicConfigResourceData) []string {
	if planned.IsNull() || planned.IsUnknown() {
		return nil
	}
	var keys []string
	for _, key := range []string{"flush.messages", "flush.ms"} {
		value, ok := planned.Elements()[key]
		if !ok {
			continue
		}
		if current != nil && !current.Properties.IsNull() && !current.Properties.IsUnknown() {
			if old, had := current.Properties.Elements()[key]; had && old.Equal(value) {
				continue
			}
		}
		keys = append(keys, key)
	}
	return keys
}

// SupportsInfiniteRetention reports whether a Platform Manager version, as GET /info returns it,
// accepts retention_time = -1. A version it cannot read counts as too old.
func SupportsInfiniteRetention(version string) bool {
	return platformVersionAtLeast(version, infiniteRetentionMajor, infiniteRetentionMinor)
}
func (r *topicConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data topicConfigResourceData

	diags := req.Config.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	topic, err := r.provider.client.GetTopic(data.Topic.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for topic config resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	if !data.KeySchemaVersion.IsNull() {
		if topic.KeyType != "AVRO" && topic.KeyType != "PROTOBUF" && topic.KeyType != "JSON_SCHEMA" {
			resp.Diagnostics.AddError(
				"CREATE request error for topic config resource",
				fmt.Sprintf("Topic doesn't have a schema-based Key Type (AVRO, PROTOBUF, or JSON_SCHEMA). Please don't set the KeySchemaVersion: %s", data.KeySchemaVersion.ValueString()))
			return
		} else {
			r.validateSchemaVersionsForCreate(topic.Embedded.KeySchema.Uid, data.KeySchemaVersion.ValueString(), resp)
			if resp.Diagnostics.HasError() {
				return
			}

		}
	}

	if !data.ValueSchemaVersion.IsNull() {
		if topic.ValueType != "AVRO" && topic.ValueType != "PROTOBUF" && topic.ValueType != "JSON_SCHEMA" {
			resp.Diagnostics.AddError(
				"CREATE request error for topic config resource",
				fmt.Sprintf("Topic doesn't have a schema-based Value Type (AVRO, PROTOBUF, or JSON_SCHEMA). Please don't set the ValueSchemaVersion: %s", data.ValueSchemaVersion))
			return
		} else {
			r.validateSchemaVersionsForCreate(topic.Embedded.ValueSchema.Uid, data.ValueSchemaVersion.ValueString(), resp)
			if resp.Diagnostics.HasError() {
				return
			}
		}
	}

	r.checkTopicConfigMaskedFields(&resp.Diagnostics, "masked_key_fields", data.MaskedKeyFields, topic.Embedded.KeySchema.Uid, strictError)
	r.checkTopicConfigMaskedFields(&resp.Diagnostics, "masked_value_fields", data.MaskedValueFields, topic.Embedded.ValueSchema.Uid, strictError)
	if resp.Diagnostics.HasError() {
		return
	}

	topicConfigRequest, err := createTopicConfigRequestFromData(ctx, &data, r)
	properties := make(map[string]interface{})
	for key, value := range data.Properties.Elements() {
		properties[key] = strings.Trim(value.String(), "\"")
	}
	topicConfigRequest.Properties = properties
	tflog.Info(ctx, fmt.Sprintf("Create topic config request %+v", topicConfigRequest))

	var topicConfig *webclient.TopicConfigResponse
	// We retry to give time to Kafka to propagate changes
	retryErr := Retry(4, 5*time.Second, func() (err error) {
		topicConfig, err = r.provider.client.CreateTopicConfig(topicConfigRequest)
		return err
	})

	if retryErr != nil {
		resp.Diagnostics.AddError("CREATE request error for topic config resource", fmt.Sprintf("Error message after retries: %s", retryErr.Error()))
		return
	}

	mapTopicConfigResponseToData(ctx, &data, topicConfig)
	if hasMaskedFields(data.MaskedKeyFields) || hasMaskedFields(data.MaskedValueFields) {
		err = RetryIf(ctx, 3, 2*time.Second, isConflict, func() error {
			return r.writeTopicConfigMaskedFields(data.Id.ValueString(), data.MaskedKeyFields, data.MaskedValueFields)
		})
		if err == nil {
			err = r.readTopicConfigMaskedFields(&data, data.MaskedKeyFields, data.MaskedValueFields)
		}
		if err != nil {
			// A warning, not an error: an error with state set taints the new topic config, and the next apply
			// replaces it (deletes the topic on this environment). With the planned fields in the state, the
			// next refresh finds them missing and the next apply stores them with Update. The plan, not the
			// configuration, has strict = false for a field set to {}.
			resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("masked_key_fields"), &data.MaskedKeyFields)...)
			resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("masked_value_fields"), &data.MaskedValueFields)...)
			if data.MaskedKeyFields.IsUnknown() {
				data.MaskedKeyFields = maskedFieldsToMap(nil)
			}
			if data.MaskedValueFields.IsUnknown() {
				data.MaskedValueFields = maskedFieldsToMap(nil)
			}
			resp.Diagnostics.AddWarning("Topic config created, but the masked fields were not stored",
				fmt.Sprintf("The topic config %s was created, but %s. Run terraform apply again to store them.", data.Id.ValueString(), err))
		}
	} else {
		data.MaskedKeyFields = maskedFieldsToMap(nil)
		data.MaskedValueFields = maskedFieldsToMap(nil)
	}
	tflog.Trace(ctx, "Created a topic config resource")
	tflog.Info(ctx, "Saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *topicConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data topicConfigResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	topicConfig, err := r.provider.client.ReadTopicConfig(data.Id.ValueString())
	if err != nil {
		if errors.Is(err, webclient.NotFoundError) {
			tflog.Warn(ctx, fmt.Sprintf("Topic config not found. Id: %s", data.Id.ValueString()))
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read topic config, got error: %s", err))
		}
		return
	}

	tflog.Info(ctx, "mapping the resource")
	mapTopicConfigResponseToData(ctx, &data, topicConfig)
	if data.KeySchemaVersion.IsNull() && data.ValueSchemaVersion.IsNull() {
		// Platform Manager shows no masked fields on a side without a schema version.
		data.MaskedKeyFields, data.MaskedValueFields = maskedFieldsToMap(nil), maskedFieldsToMap(nil)
	} else if err := r.readTopicConfigMaskedFields(&data, data.MaskedKeyFields, data.MaskedValueFields); err != nil {
		// A warning, so a failed read of the masked fields does not stop every plan. The state keeps the old values.
		resp.Diagnostics.AddWarning("Masked fields of the topic config not read",
			fmt.Sprintf("The masked fields of topic config %s keep their earlier values, because %s", data.Id.ValueString(), err))
	}

	tflog.Info(ctx, "saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *topicConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data topicConfigResourceData
	var stateData topicConfigResourceData

	diags := req.Plan.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)
	diags = req.State.Get(ctx, &stateData)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}
	refuseRemovedSchemaVersion(&resp.Diagnostics, "key_schema_version", data.KeySchemaVersion, stateData.KeySchemaVersion)
	refuseRemovedSchemaVersion(&resp.Diagnostics, "value_schema_version", data.ValueSchemaVersion, stateData.ValueSchemaVersion)
	if resp.Diagnostics.HasError() {
		return
	}

	if data.Topic != stateData.Topic {
		resp.Diagnostics.AddError("Client Error", "API does not allow updating the topic field of a topic config. Please delete and recreate the resource.")
		return
	}
	if data.Environment != stateData.Environment {
		resp.Diagnostics.AddError("Client Error", "API does not allow updating the environment field of a topic config. Please delete and recreate the resource.")
		return
	}
	if data.Partitions != stateData.Partitions {
		resp.Diagnostics.AddError("Client Error", "API does not allow updating the partitions field of a topic config. Please delete and recreate the resource.")
		return
	}

	topic, err := r.provider.client.GetTopic(data.Topic.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for topic config resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	if !data.KeySchemaVersion.IsNull() {
		if topic.KeyType != "AVRO" && topic.KeyType != "PROTOBUF" && topic.KeyType != "JSON_SCHEMA" {
			resp.Diagnostics.AddError(
				"UPDATE request error for topic config resource",
				fmt.Sprintf("Topic doesn't have a schema-based Key Type (AVRO, PROTOBUF, or JSON_SCHEMA). Please don't set the KeySchemaVersion: %s", data.KeySchemaVersion.ValueString()))
			return
		} else {
			r.validateSchemaVersionsForUpdate(topic.Embedded.KeySchema.Uid, data.KeySchemaVersion.ValueString(), resp)
			if resp.Diagnostics.HasError() {
				return
			}

		}
	}

	if !data.ValueSchemaVersion.IsNull() {
		if topic.ValueType != "AVRO" && topic.ValueType != "PROTOBUF" && topic.ValueType != "JSON_SCHEMA" {
			resp.Diagnostics.AddError(
				"UPDATE request error for topic config resource",
				fmt.Sprintf("Topic doesn't have a schema-based Value Type (AVRO, PROTOBUF, or JSON_SCHEMA). Please don't set the ValueSchemaVersion: %s", data.ValueSchemaVersion))
			return
		} else {
			r.validateSchemaVersionsForUpdate(topic.Embedded.ValueSchema.Uid, data.ValueSchemaVersion.ValueString(), resp)
			if resp.Diagnostics.HasError() {
				return
			}
		}
	}

	maskedChanged, err := r.planTopicConfigMaskedFieldsUpdate(&data, &stateData)
	if err != nil {
		resp.Diagnostics.AddError("UPDATE request error for topic config resource", err.Error())
		return
	}
	if maskedChanged {
		r.checkTopicConfigMaskedFields(&resp.Diagnostics, "masked_key_fields", data.MaskedKeyFields, topic.Embedded.KeySchema.Uid, strictError)
		r.checkTopicConfigMaskedFields(&resp.Diagnostics, "masked_value_fields", data.MaskedValueFields, topic.Embedded.ValueSchema.Uid, strictError)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	topicConfigRequest, err := createTopicConfigRequestFromData(ctx, &data, r)
	if err != nil {
		resp.Diagnostics.AddError("Error creating UPDATE request struct for topic config resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	var oldPropertiesState map[string]string
	req.State.GetAttribute(ctx, path.Root("properties"), &oldPropertiesState)

	properties := make(map[string]interface{})

	for key, _ := range oldPropertiesState {
		properties[key] = nil
	}

	for key, value := range data.Properties.Elements() {
		properties[key] = strings.Trim(value.String(), "\"")
	}

	topicConfigRequest.Properties = properties

	tflog.Info(ctx, fmt.Sprintf("Update topic config request %+v", topicConfigRequest))

	// Retry logic for updating the topic config
	var topicConfig *webclient.TopicConfigResponse
	err = Retry(3, 2*time.Second, func() error {
		var updateErr error
		topicConfig, updateErr = r.provider.client.UpdateTopicConfig(data.Id.ValueString(), topicConfigRequest)
		return updateErr
	})

	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update topic config after retries, got error: %s", err))
		return
	}

	mapTopicConfigResponseToData(ctx, &data, topicConfig)
	if maskedChanged {
		err = RetryIf(ctx, 3, 2*time.Second, isConflict, func() error {
			return r.writeTopicConfigMaskedFields(data.Id.ValueString(), data.MaskedKeyFields, data.MaskedValueFields)
		})
		if err == nil {
			err = r.readTopicConfigMaskedFields(&data, data.MaskedKeyFields, data.MaskedValueFields)
		}
		if err != nil {
			// Save the update with the old masked fields, so the next apply stores them again.
			data.MaskedKeyFields = stateData.MaskedKeyFields
			data.MaskedValueFields = stateData.MaskedValueFields
			resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
			resp.Diagnostics.AddError("UPDATE request error for topic config resource",
				fmt.Sprintf("The topic config %s was updated, but %s", data.Id.ValueString(), err))
			return
		}
	}
	tflog.Trace(ctx, "Updated a topic config resource")
	tflog.Info(ctx, "Saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *topicConfigResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data topicConfigResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Retry logic for deleting the topic config to give time for Kafka to propagate changes
	err := Retry(3, 3*time.Second, func() error {
		return ignoreGone(r.provider.client.DeleteTopicConfig(data.Id.ValueString()))
	})
	if err != nil {
		resp.Diagnostics.AddError("Client Error", withOrderingHint(fmt.Sprintf("Unable to delete topic config after retries, got error: %s", err)))
		return
	}
}

func (r *topicConfigResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importByIDOrKey(ctx, req, resp, importByNamePrefix, func(key string) (string, error) {
		return findTopicConfigID(r.provider.client, key)
	})
}

func createTopicConfigRequestFromData(ctx context.Context, data *topicConfigResourceData, r *topicConfigResource) (webclient.TopicConfigRequest, error) {
	rawTopic, err := data.Topic.ToTerraformValue(ctx)
	if err != nil {
		return webclient.TopicConfigRequest{}, err
	}
	var topic string
	err = rawTopic.As(&topic)
	if err != nil {
		return webclient.TopicConfigRequest{}, err
	}
	topic = fmt.Sprintf("%s/streams/%v", r.provider.client.ApiURL, topic)

	rawEnvironment, err := data.Environment.ToTerraformValue(ctx)
	if err != nil {
		return webclient.TopicConfigRequest{}, err
	}
	var environment string
	err = rawEnvironment.As(&environment)
	if err != nil {
		return webclient.TopicConfigRequest{}, err
	}
	environment = fmt.Sprintf("%s/environments/%v", r.provider.client.ApiURL, environment)

	topicConfigRequest := webclient.TopicConfigRequest{
		Partitions:    int(data.Partitions.ValueInt64()),
		RetentionTime: data.RetentionTime.ValueInt64(),
		Stream:        topic,
		Environment:   environment,
	}

	// optional fields
	if !data.KeySchemaVersion.IsNull() {
		topicConfigRequest.KeySchemaVersion = fmt.Sprintf("%s/schemas/%v", r.provider.client.ApiURL, data.KeySchemaVersion.ValueString())
	}
	if !data.ValueSchemaVersion.IsNull() {
		topicConfigRequest.ValueSchemaVersion = fmt.Sprintf("%s/schemas/%v", r.provider.client.ApiURL, data.ValueSchemaVersion.ValueString())
	}
	if !data.Force.IsNull() {
		topicConfigRequest.Force = data.Force.ValueBool()
	}

	return topicConfigRequest, nil
}

func mapTopicConfigResponseToData(ctx context.Context, data *topicConfigResourceData, topicConfig *webclient.TopicConfigResponse) {
	data.Id = types.StringValue(topicConfig.Uid)
	data.Partitions = types.Int64Value(int64(topicConfig.Partitions))
	data.RetentionTime = types.Int64Value(topicConfig.RetentionTime)
	data.Topic = types.StringValue(topicConfig.Embedded.Stream.Uid)
	data.Environment = types.StringValue(topicConfig.Embedded.Environment.Uid)
	data.Properties = utils.HandlePropertiesMapping(ctx, topicConfig.Properties)

	// Map schema versions if they exist
	// TODO get from embedded instead of getting during `CreateTopicConfig`
	if topicConfig.KeySchemaVersion != "" {
		data.KeySchemaVersion = types.StringValue(topicConfig.KeySchemaVersion)
	} else {
		data.KeySchemaVersion = types.StringNull()
	}

	if topicConfig.ValueSchemaVersion != "" {
		data.ValueSchemaVersion = types.StringValue(topicConfig.ValueSchemaVersion)
	} else {
		data.ValueSchemaVersion = types.StringNull()
	}
}

func (r *topicConfigResource) validateSchemaVersionsForUpdate(schemaUid string, schemaVersionUid string, resp *resource.UpdateResponse) {
	keySchemaVersions, err := r.provider.client.GetSchemaVersionsBySchema(fmt.Sprintf("%s/schemas/%v", r.provider.client.ApiURL, schemaUid))
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for topic config resource",
			fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	var isValidKeySchemaVersion = false
	for _, value := range keySchemaVersions.Embedded.SchemaVersion {
		if value.Uid == schemaVersionUid {
			isValidKeySchemaVersion = true
			break
		}
	}

	if !isValidKeySchemaVersion {
		resp.Diagnostics.AddError("CREATE request error for topic config resource",
			fmt.Sprintf("Error message: %s", schemaVersionUid+" is invalid schema id."))
		return
	}
}

func (r *topicConfigResource) validateSchemaVersionsForCreate(schemaUid string, schemaVersionUid string, resp *resource.CreateResponse) {
	schemaVersions, err := r.provider.client.GetSchemaVersionsBySchema(fmt.Sprintf("%s/schemas/%v", r.provider.client.ApiURL, schemaUid))
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for topic config resource",
			fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	var isValidKeySchemaVersion = false
	for _, value := range schemaVersions.Embedded.SchemaVersion {
		if value.Uid == schemaVersionUid {
			isValidKeySchemaVersion = true
			break
		}
	}

	if !isValidKeySchemaVersion {
		resp.Diagnostics.AddError("CREATE request error for topic config resource",
			fmt.Sprintf("Error message: %s", schemaVersionUid+" is invalid schema id."))
		return
	}
}
