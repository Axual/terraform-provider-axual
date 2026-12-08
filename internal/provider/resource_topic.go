package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	custom_validator "axual.com/terraform-provider-axual/internal/custom-validator"
	"axual.com/terraform-provider-axual/internal/provider/utils"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &topicResource{}
var _ resource.ResourceWithImportState = &topicResource{}
var _ resource.ResourceWithModifyPlan = &topicResource{}

func NewTopicResource(provider AxualProvider) resource.Resource {
	return &topicResource{
		provider: provider,
	}
}

type topicResource struct {
	provider AxualProvider
}

type topicResourceData struct {
	Name            types.String `tfsdk:"name"`
	Description     types.String `tfsdk:"description"`
	KeyType         types.String `tfsdk:"key_type"`
	KeySchema       types.String `tfsdk:"key_schema"`
	ValueType       types.String `tfsdk:"value_type"`
	ValueSchema     types.String `tfsdk:"value_schema"`
	Owners          types.String `tfsdk:"owners"`
	Viewers         types.Set    `tfsdk:"viewers"`
	RetentionPolicy types.String `tfsdk:"retention_policy"`
	Id              types.String `tfsdk:"id"`
	Properties      types.Map    `tfsdk:"properties"`
	Tags            types.Set    `tfsdk:"tags"`
	Confidentiality types.String `tfsdk:"confidentiality"`
	Integrity       types.String `tfsdk:"integrity"`
}

func (r *topicResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_topic"
}

func (r *topicResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "A topic represents a flow of information (messages), which is continuously updated. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the topic: 3 to 180 characters, letters, numbers, dots, dashes and underscores, not starting with an underscore, dot or dash. The topic name is usually discussed and finalized as part of the Intake session or a follow up.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, 180),
					stringvalidator.RegexMatches(regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`), "can only contain letters, numbers, dots, dashes and underscores, but cannot begin with an underscore, dot or dash"),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "A text describing the purpose of the topic.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"key_type": schema.StringAttribute{
				MarkdownDescription: "The key type: `AVRO`, `JSON_SCHEMA` or `PROTOBUF` (these need `key_schema`), or `JSON`, `String`, `Binary` or `Xml`. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#key-type",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("AVRO", "JSON", "Binary", "String", "Xml", "PROTOBUF", "JSON_SCHEMA"),
				},
			},
			"key_schema": schema.StringAttribute{
				MarkdownDescription: "The ID of the key schema (`schema_id` of an `axual_schema_version`). Required when `key_type` is `AVRO`, `PROTOBUF` or `JSON_SCHEMA`.",
				Optional:            true,
			},
			"value_type": schema.StringAttribute{
				MarkdownDescription: "The value type: `AVRO`, `JSON_SCHEMA` or `PROTOBUF` (these need `value_schema`), or `JSON`, `String`, `Binary` or `Xml`. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#value-type",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("AVRO", "JSON", "Binary", "String", "Xml", "PROTOBUF", "JSON_SCHEMA"),
				},
			},
			"value_schema": schema.StringAttribute{
				MarkdownDescription: "The ID of the value schema (`schema_id` of an `axual_schema_version`). Required when `value_type` is `AVRO`, `PROTOBUF` or `JSON_SCHEMA`.",
				Optional:            true,
			},
			"owners": schema.StringAttribute{
				MarkdownDescription: "The team owning this topic. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#topic-owner",
				Required:            true,
			},
			"viewers": schema.SetAttribute{
				MarkdownDescription: "The Viewer Groups of this topic. Topic Viewer Groups define which Groups are authorized to View Topic Configurations, regardless of ownership and visibility. Read more: https://docs.axual.io/axual/2026.1/self-service/user-group-management.html#viewer-groups",
				Optional:            true,
				ElementType:         types.StringType,
				Validators: []validator.Set{
					custom_validator.NewNonEmptySetValidator(),
				},
			},
			"retention_policy": schema.StringAttribute{
				MarkdownDescription: "Designate the retention policy to use on old log segments. Only these values are allowed: `compact`, `delete`, `compact,delete`  Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#retention-policy",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("compact", "delete", "compact,delete"),
				},
			},
			// Optional+Computed: omitting properties from config keeps the previous state (no-op).
			// To remove all properties, set properties = {} explicitly.
			"properties": schema.MapAttribute{
				MarkdownDescription: "Properties of the topic, as key and value pairs. Leaving it out keeps the properties the topic has; `properties = {}` removes them. Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html#topic-properties",
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				PlanModifiers: []planmodifier.Map{
					mapplanmodifier.UseStateForUnknown(),
				},
			},
			"tags": schema.SetAttribute{
				MarkdownDescription: "Tags of the topic, as shown in the Self-Service UI. Leave it out to keep the tags the topic has; `tags = []` removes all tags.",
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				Validators: []validator.Set{
					setvalidator.ValueStringsAre(stringvalidator.LengthBetween(1, 255)),
				},
				PlanModifiers: []planmodifier.Set{
					setplanmodifier.UseStateForUnknown(),
				},
			},
			"confidentiality": topicLevelAttribute("confidentiality", "axual_confidentiality_level"),
			"integrity":       topicLevelAttribute("integrity", "axual_integrity_level"),
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Topic unique identifier",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// topicLevelAttribute is the confidentiality or integrity level of a topic.
func topicLevelAttribute(kind string, dataSource string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: fmt.Sprintf("The ID of the %[1]s level of the topic (`id` of an `%[2]s` data source). "+
			"Needed for a new topic when the tenant has data classification on, and not possible for a new topic while it is off. "+
			"Leave it out to keep the current level. A level cannot be removed.", kind, dataSource),
		Optional: true,
		Computed: true,
		Validators: []validator.String{
			stringvalidator.LengthAtLeast(1),
		},
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
		},
	}
}

func (r *topicResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data topicResourceData

	diags := req.Config.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	topicRequest, err := createTopicRequestFromData(ctx, &data, r)
	if err != nil {
		resp.Diagnostics.AddError("Error creating CREATE request struct for topic resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	if data.Properties.Elements() != nil {
		properties := make(map[string]interface{})
		for key, value := range data.Properties.Elements() {
			properties[key] = strings.Trim(value.String(), "\"")
		}
		topicRequest.Properties = properties
	}

	body, _ := json.Marshal(topicRequest)
	tflog.Info(ctx, fmt.Sprintf("Create topic request %s", body))
	topic, err := r.provider.client.CreateTopic(topicRequest)
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for topic resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	configured := data
	mapTopicResponseToData(ctx, &data, topic)
	for _, level := range []struct {
		name             string
		configured, kept types.String
	}{
		{"confidentiality", configured.Confidentiality, data.Confidentiality},
		{"integrity", configured.Integrity, data.Integrity},
	} {
		if !level.configured.IsNull() && level.kept.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root(level.name), fmt.Sprintf("Platform Manager did not keep the %s level", level.name),
				fmt.Sprintf("Platform Manager created topic %s without the %s level, because data classification is off. "+
					"Switch it on, or leave out %s.", data.Name.ValueString(), level.name, level.name))
		}
	}
	tflog.Trace(ctx, "Created a topic resource")
	tflog.Info(ctx, "Saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *topicResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data topicResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	topic, err := r.provider.client.GetTopic(data.Id.ValueString())
	if err != nil {
		if errors.Is(err, webclient.NotFoundError) {
			tflog.Warn(ctx, fmt.Sprintf("Topic not found. Id: %s", data.Id.ValueString()))
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("READ request error for topic resource", fmt.Sprintf("Error message: %s", err.Error()))
		}
		return
	}

	tflog.Info(ctx, "mapping the resource")
	mapTopicResponseToData(ctx, &data, topic)

	tflog.Info(ctx, "Saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *topicResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data topicResourceData

	diags := req.Plan.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}
	topicRequest, err := createTopicRequestFromData(ctx, &data, r)
	if err != nil {
		resp.Diagnostics.AddError("Error creating UPDATE request struct for topic resource", fmt.Sprintf("Error message: %s", err.Error()))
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

	topicRequest.Properties = properties

	body, _ := json.Marshal(topicRequest)
	tflog.Info(ctx, fmt.Sprintf("Update topic request %s", body))
	if _, err := r.provider.client.UpdateTopic(data.Id.ValueString(), topicRequest); err != nil {
		resp.Diagnostics.AddError("UPDATE request error for topic resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	// The answer to the PATCH has no confidentiality and integrity levels, so read the topic again.
	topic, err := r.provider.client.GetTopic(data.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("READ request error for topic resource", fmt.Sprintf("Unable to read the topic after the update: %s", err.Error()))
		return
	}

	mapTopicResponseToData(ctx, &data, topic)
	tflog.Trace(ctx, "Updated a topic resource")
	tflog.Info(ctx, "Saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *topicResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data topicResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Retry logic for deleting the topic to give time for Kafka to propagate changes
	err := Retry(3, 3*time.Second, func() error {
		return ignoreGone(r.provider.client.DeleteTopic(data.Id.ValueString()))
	})
	if err != nil {
		resp.Diagnostics.AddError("DELETE request error for topic resource", fmt.Sprintf("Error message after retries: %s", err.Error()))
		return
	}
}

func (r *topicResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importByIDOrKey(ctx, req, resp, importByNamePrefix, func(key string) (string, error) {
		return findTopicIDByName(r.provider.client, key)
	})
}

func createTopicRequestFromData(ctx context.Context, data *topicResourceData, r *topicResource) (webclient.TopicRequest, error) {
	rawOwners, err := data.Owners.ToTerraformValue(ctx)
	if err != nil {
		return webclient.TopicRequest{}, err
	}
	var owners string
	err = rawOwners.As(&owners)
	if err != nil {
		return webclient.TopicRequest{}, err
	}
	owners = fmt.Sprintf("%s/groups/%v", r.provider.client.ApiURL, owners)

	var keySchema string
	keyType := data.KeyType.ValueString()
	if keyType == "AVRO" || keyType == "PROTOBUF" || keyType == "JSON_SCHEMA" {
		if !data.KeySchema.IsNull() {
			keySchema = fmt.Sprintf("%s/schemas/%v", r.provider.client.ApiURL, data.KeySchema.ValueString())
		} else {
			return webclient.TopicRequest{}, fmt.Errorf("KeyType is %s but KeySchema is null", keyType)
		}
	}

	var valueSchema string
	valueType := data.ValueType.ValueString()
	if valueType == "AVRO" || valueType == "PROTOBUF" || valueType == "JSON_SCHEMA" {
		if !data.ValueSchema.IsNull() {
			valueSchema = fmt.Sprintf("%s/schemas/%v", r.provider.client.ApiURL, data.ValueSchema.ValueString())
		} else {
			return webclient.TopicRequest{}, fmt.Errorf("ValueType is %s but ValueSchema is null", valueType)
		}
	}

	viewers := []string{}
	if !data.Viewers.IsNull() {
		var viewerUIDs []string
		diags := data.Viewers.ElementsAs(ctx, &viewerUIDs, false)
		if diags.HasError() {
			return webclient.TopicRequest{}, fmt.Errorf("failed to extract viewers: %v", diags)
		}

		for _, viewer := range viewerUIDs {
			fullURL := fmt.Sprintf("%s/groups/%v", r.provider.client.ApiURL, viewer)
			viewers = append(viewers, fullURL)
		}
	}

	topicRequest := webclient.TopicRequest{
		Name:            data.Name.ValueString(),
		KeyType:         data.KeyType.ValueString(),
		KeySchema:       keySchema,
		ValueType:       data.ValueType.ValueString(),
		ValueSchema:     valueSchema,
		Owners:          owners,
		Viewers:         viewers,
		RetentionPolicy: data.RetentionPolicy.ValueString(),
	}

	// optional fields
	if !data.Description.IsNull() {
		topicRequest.Description = data.Description.ValueString()
	}
	if !data.Tags.IsNull() && !data.Tags.IsUnknown() {
		tags := make([]string, 0, len(data.Tags.Elements()))
		if diags := data.Tags.ElementsAs(ctx, &tags, false); diags.HasError() {
			return webclient.TopicRequest{}, fmt.Errorf("failed to extract tags: %v", diags)
		}
		topicRequest.Tags = &tags
	}
	if !data.Confidentiality.IsNull() && !data.Confidentiality.IsUnknown() {
		topicRequest.Confidentiality = fmt.Sprintf("%s/%s/%s", r.provider.client.ApiURL, webclient.ConfidentialitiesPath, data.Confidentiality.ValueString())
	}
	if !data.Integrity.IsNull() && !data.Integrity.IsUnknown() {
		topicRequest.Integrity = fmt.Sprintf("%s/%s/%s", r.provider.client.ApiURL, webclient.IntegritiesPath, data.Integrity.ValueString())
	}
	return topicRequest, nil
}

func mapTopicResponseToData(ctx context.Context, data *topicResourceData, topic *webclient.TopicResponse) {
	data.Id = types.StringValue(topic.Uid)
	data.Name = types.StringValue(topic.Name)
	data.KeyType = types.StringValue(topic.KeyType)
	data.ValueType = types.StringValue(topic.ValueType)
	data.Owners = types.StringValue(topic.Embedded.Owners.Uid)
	data.RetentionPolicy = types.StringValue(topic.RetentionPolicy)
	data.Properties = utils.HandlePropertiesMapping(ctx, topic.Properties)
	tags, diags := types.SetValueFrom(ctx, types.StringType, append([]string{}, topic.Tags...))
	if diags.HasError() {
		tflog.Error(ctx, "Error creating tags set")
	}
	data.Tags = tags
	data.Confidentiality = topicLevelValue(topic.Embedded.Confidentiality)
	data.Integrity = topicLevelValue(topic.Embedded.Integrity)

	// Optional fields
	if topic.Description == nil || len(topic.Description.(string)) == 0 {
		data.Description = types.StringNull()
	} else {
		data.Description = types.StringValue(topic.Description.(string))
	}

	if topic.Embedded.Viewers == nil || len(topic.Embedded.Viewers) == 0 {
		data.Viewers = types.SetNull(types.StringType)
	} else {
		viewerSet := make([]attr.Value, len(topic.Embedded.Viewers))
		for i, viewer := range topic.Embedded.Viewers {
			viewerSet[i] = types.StringValue(viewer.Uid)
		}
		viewers, diags := types.SetValue(types.StringType, viewerSet)
		if diags.HasError() {
			tflog.Error(ctx, "Error creating viewers set")
		}
		data.Viewers = viewers
	}

	keyType := data.KeyType.ValueString()
	if keyType == "AVRO" || keyType == "PROTOBUF" || keyType == "JSON_SCHEMA" {
		data.KeySchema = utils.SetStringValue(topic.Embedded.KeySchema.Uid)
	} else {
		data.KeySchema = types.StringNull()
	}

	valueType := data.ValueType.ValueString()
	if valueType == "AVRO" || valueType == "PROTOBUF" || valueType == "JSON_SCHEMA" {
		data.ValueSchema = utils.SetStringValue(topic.Embedded.ValueSchema.Uid)
	} else {
		data.ValueSchema = types.StringNull()
	}
}

func topicLevelValue(level *webclient.TopicLevel) types.String {
	if level == nil || level.Uid == "" {
		return types.StringNull()
	}
	return types.StringValue(level.Uid)
}

// ModifyPlan warns about a change of name, key_type, value_type, key_schema or value_schema while the
// topic has topic configs: Platform Manager refuses it then ("... cannot be changed because the stream
// has active stream configuration."). Without topic configs, Platform Manager changes them in place.
func (r *topicResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.provider.client == nil {
		return
	}
	var plan, state topicResourceData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	r.checkLevelIds(&plan, &state, resp)
	if req.State.Raw.IsNull() {
		r.checkLevelsOfNewTopic(ctx, req, resp)
		return
	}
	var changed []string
	for _, field := range []struct {
		name             string
		planned, current types.String
	}{
		{"name", plan.Name, state.Name},
		{"key_type", plan.KeyType, state.KeyType},
		{"key_schema", plan.KeySchema, state.KeySchema},
		{"value_type", plan.ValueType, state.ValueType},
		{"value_schema", plan.ValueSchema, state.ValueSchema},
	} {
		if changedKnown(field.planned, field.current) {
			changed = append(changed, field.name)
		}
	}
	if len(changed) == 0 {
		return
	}
	found, err := r.provider.client.FindTopicConfigsByTopic(fmt.Sprintf("%s/streams/%s", r.provider.client.ApiURL, state.Id.ValueString()))
	if err != nil || len(found.Embedded.TopicConfigs) == 0 {
		// Without topic configs (or when they cannot be read) there is nothing to warn about.
		return
	}
	for _, name := range changed {
		resp.Diagnostics.AddAttributeWarning(path.Root(name), fmt.Sprintf("%s cannot be changed while the topic has topic configs", name),
			fmt.Sprintf("Platform Manager refuses a change of `%s` while the topic has topic configs (it has %d), so the apply "+
				"fails unless it also removes them. Removing a topic config deletes the Kafka topic and its messages in that environment.",
				name, len(found.Embedded.TopicConfigs)))
	}
}

// checkLevelIds fails the plan when a new or changed level ID is not a level of the tenant. Platform Manager ignores
// an unknown ID: with data classification off it removes the level of the topic.
func (r *topicResource) checkLevelIds(plan, state *topicResourceData, resp *resource.ModifyPlanResponse) {
	for _, level := range []struct {
		name, path, dataSource string
		planned, current       types.String
	}{
		{"confidentiality", webclient.ConfidentialitiesPath, "axual_confidentiality_level", plan.Confidentiality, state.Confidentiality},
		{"integrity", webclient.IntegritiesPath, "axual_integrity_level", plan.Integrity, state.Integrity},
	} {
		if level.planned.IsNull() || level.planned.IsUnknown() || level.planned.Equal(level.current) {
			continue
		}
		err := r.provider.client.CheckDataClassificationLevel(level.path, level.planned.ValueString())
		if errors.Is(err, webclient.NotFoundError) {
			resp.Diagnostics.AddAttributeError(path.Root(level.name), fmt.Sprintf("Unknown %s level", level.name),
				fmt.Sprintf("The tenant has no %s level with ID %q. Use the id of an %s data source.",
					level.name, level.planned.ValueString(), level.dataSource))
		}
	}
}

// checkLevelsOfNewTopic fails the plan of a new topic with a confidentiality or integrity level while the tenant has
// data classification off: Platform Manager then creates the topic without the levels. A change of the levels of an
// existing topic works in both cases.
func (r *topicResource) checkLevelsOfNewTopic(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var levels []string
	for _, name := range []string{"confidentiality", "integrity"} {
		var value types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), &value)...)
		if !value.IsNull() {
			levels = append(levels, name)
		}
	}
	if len(levels) == 0 || resp.Diagnostics.HasError() {
		return
	}
	tenant, err := r.provider.client.GetTenant()
	if err != nil || tenant.DataClassificationEnabled {
		// When the tenant cannot be read, the check after the create still finds a level that was not kept.
		return
	}
	for _, name := range levels {
		resp.Diagnostics.AddAttributeError(path.Root(name), "Data classification is off",
			fmt.Sprintf("The tenant has data classification off, so Platform Manager would create the topic without the %s level. "+
				"Switch data classification on in the tenant settings, or leave out %s.", name, name))
	}
}
