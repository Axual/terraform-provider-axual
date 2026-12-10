package provider

import (
	webclient "axual-webclient"
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Lengths the API enforces on a Flink Cluster, from FlinkClusterConstants and CoreConstants:
// name, workspace, namespace and deployment target share DEFAULT_ENTITY_NAME_MAX_LENGTH, the url
// uses DEFAULT_ENTITY_URL_MAX_LENGTH, and the description is capped at 255 on both the entity and
// the request DTO.
const (
	flinkClusterNameMinLength        = 3
	flinkClusterNameMaxLength        = 50
	flinkClusterDescriptionMaxLength = 255
	flinkClusterUrlMaxLength         = 255
)

var _ resource.Resource = &flinkClusterResource{}
var _ resource.ResourceWithImportState = &flinkClusterResource{}
var _ resource.ResourceWithModifyPlan = &flinkClusterResource{}

// The Flink Cluster API with an owner and authorized groups is on Platform Manager master, which reports
// 16.1.0-SNAPSHOT and is released as 17.0.0.
const flinkClusterMajor, flinkClusterMinor = 16, 1

func NewFlinkClusterResource(provider AxualProvider) resource.Resource {
	return &flinkClusterResource{
		provider: provider,
	}
}

type flinkClusterResource struct {
	provider AxualProvider
}

type FlinkClusterResourceData struct {
	Id               types.String `tfsdk:"id"`
	InstanceId       types.String `tfsdk:"instance_id"`
	ClusterId        types.String `tfsdk:"cluster_id"`
	Name             types.String `tfsdk:"name"`
	Description      types.String `tfsdk:"description"`
	Url              types.String `tfsdk:"url"`
	Workspace        types.String `tfsdk:"workspace"`
	Namespace        types.String `tfsdk:"namespace"`
	DeploymentTarget types.String `tfsdk:"deployment_target"`
	ApiToken         types.String `tfsdk:"api_token"`
	SchemaRegistries types.List   `tfsdk:"schema_registries"`
	Owners           types.String `tfsdk:"owners"`
	AuthorizedGroups types.Set    `tfsdk:"authorized_groups"`
}

func (r *flinkClusterResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_flink_cluster"
}

func (r *flinkClusterResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A Flink Cluster registers a Ververica Platform namespace on an Instance-Cluster, so Flink SQL applications can be deployed to it.",
		Attributes: map[string]schema.Attribute{
			"instance_id": schema.StringAttribute{
				MarkdownDescription: "The Uid of the Instance this Flink Cluster belongs to.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"cluster_id": schema.StringAttribute{
				MarkdownDescription: "The Uid of the Cluster this Flink Cluster belongs to.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Human-readable name of the Flink Cluster. Must be between 3 and 50 characters, and unique within your tenant. Platform Manager does not allow renaming, so changing the name destroys and re-creates the Flink Cluster.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(flinkClusterNameMinLength, flinkClusterNameMaxLength),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"owners": schema.StringAttribute{
				MarkdownDescription: "The id of the Group that owns the Flink Cluster, for example `data.axual_group.platform_team.id`. Members of the owner Group can change `authorized_groups`, but owning it does not allow deploying to it: add the Group to `authorized_groups` for that. Only a Platform Admin can change `owners` and the other attributes.",
				Required:            true,
			},
			"authorized_groups": schema.SetAttribute{
				MarkdownDescription: "The ids of the Groups that may deploy Flink SQL applications to the Flink Cluster. Leave it out to keep the Groups the Flink Cluster has; `authorized_groups = []` removes all of them. **A Flink Cluster without authorized Groups accepts no deployments, from the owner Group either.** A Group cannot be removed while it has a running Flink SQL deployment on this Flink Cluster.",
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Set{
					setplanmodifier.UseStateForUnknown(),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "A short description of the Flink Cluster. Must be at most 255 characters.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(flinkClusterDescriptionMaxLength),
				},
			},
			"url": schema.StringAttribute{
				MarkdownDescription: "Ververica Platform base URL, e.g. `https://vvp.internal`. Must be at most 255 characters.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(flinkClusterUrlMaxLength),
				},
			},
			"workspace": schema.StringAttribute{
				MarkdownDescription: "Ververica workspace name, e.g. `defaultworkspace`. Must be at most 50 characters.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(flinkClusterNameMaxLength),
				},
			},
			"namespace": schema.StringAttribute{
				MarkdownDescription: "Ververica namespace name, e.g. `default`. Must be at most 50 characters.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(flinkClusterNameMaxLength),
				},
			},
			"deployment_target": schema.StringAttribute{
				MarkdownDescription: "Ververica deployment target name, e.g. `default-target`. Must be at most 50 characters.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(flinkClusterNameMaxLength),
				},
			},
			"schema_registries": schema.ListNestedAttribute{
				MarkdownDescription: "Schema registries the Flink Cluster reads schemas from. Required for Flink SQL jobs over AVRO topics: the platform injects the url into the generated table DDL. When more than one is configured, a job using `'value.format' = 'avro-confluent'` uses the first Confluent-type registry in the list.",
				Optional:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"type": schema.StringAttribute{
							MarkdownDescription: "Schema registry type: `CONFLUENT` or `APICURIO`.",
							Required:            true,
							Validators: []validator.String{
								stringvalidator.OneOf("CONFLUENT", "APICURIO"),
							},
						},
						"url": schema.StringAttribute{
							MarkdownDescription: "Base URL of the schema registry API, e.g. `https://apicurio.example.com/apis/ccompat/v7` for Confluent compatibility.",
							Required:            true,
							Validators: []validator.String{
								stringvalidator.LengthAtMost(flinkClusterUrlMaxLength),
							},
						},
					},
				},
			},
			"api_token": schema.StringAttribute{
				MarkdownDescription: "Ververica namespace-scoped API token. This field is Sensitive and will not be displayed in server log outputs when using Terraform commands.",
				Required:            true,
				Sensitive:           true,
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Flink Cluster unique identifier",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// ModifyPlan refuses to create or change a Flink Cluster on a Platform Manager older than 17.0.0. Such a
// Platform Manager ignores owners and authorized_groups, so the apply would fail with "Provider produced
// inconsistent result after apply". A destroy and a plan without changes are not checked.
func (r *flinkClusterResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.provider.client == nil {
		return
	}
	if !req.State.Raw.IsNull() && req.Plan.Raw.Equal(req.State.Raw) {
		return
	}
	version, err := r.provider.client.GetPlatformVersion()
	olderDoes := "It has no Flink Clusters."
	if platformVersionAtLeast(version, 16, 0) {
		olderDoes = "It has no owners and authorized_groups for a Flink Cluster, so the apply would fail. Use provider 3.2.x for a Flink Cluster, or register the Flink Cluster in Self-Service."
	}
	requirePlatformVersion(&resp.Diagnostics, version, err, path.Root("owners"), "axual_flink_cluster", flinkClusterMajor, flinkClusterMinor, olderDoes)
}

func (r *flinkClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data FlinkClusterResourceData

	diags := req.Config.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	flinkClusterRequest := createFlinkClusterRequestFromData(&data)

	flinkCluster, err := r.provider.client.CreateFlinkCluster(data.InstanceId.ValueString(), data.ClusterId.ValueString(), flinkClusterRequest)
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for flink cluster resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	mapFlinkClusterResponseToData(&data, flinkCluster)
	tflog.Info(ctx, "created Flink Cluster")

	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *flinkClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data FlinkClusterResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	flinkCluster, err := r.provider.client.GetFlinkCluster(data.InstanceId.ValueString(), data.ClusterId.ValueString(), data.Id.ValueString())
	if err != nil {
		if isGone(err) {
			tflog.Warn(ctx, fmt.Sprintf("Flink Cluster not found. Id: %s", data.Id.ValueString()))
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read Flink Cluster, got error: %s", err))
		}
		return
	}

	mapFlinkClusterResponseToData(&data, flinkCluster)

	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *flinkClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, state FlinkClusterResourceData

	diags := req.Plan.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	flinkClusterRequest := updateFlinkClusterRequestFromData(&data, &state)

	flinkCluster, err := r.provider.client.UpdateFlinkCluster(data.InstanceId.ValueString(), data.ClusterId.ValueString(), data.Id.ValueString(), flinkClusterRequest)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update Flink Cluster, got error: %s", err))
		return
	}

	mapFlinkClusterResponseToData(&data, flinkCluster)

	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *flinkClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data FlinkClusterResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	err := ignoreGone(r.provider.client.DeleteFlinkCluster(data.InstanceId.ValueString(), data.ClusterId.ValueString(), data.Id.ValueString()))
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete Flink Cluster, got error: %s", err))
		return
	}
}

// ImportState accepts an id of the form "instance_id/cluster_id/flink_cluster_id",
// since the Flink Cluster's own uid is not unique without the instance/cluster it lives on.
func (r *flinkClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		resp.Diagnostics.AddError(
			"Unexpected Import Identifier",
			fmt.Sprintf("Expected import identifier with format: instance_id/cluster_id/flink_cluster_id. Got: %q", req.ID),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("instance_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster_id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[2])...)
}

func createFlinkClusterRequestFromData(data *FlinkClusterResourceData) webclient.FlinkClusterRequest {
	// A removed description is sent as an explicit null, which is what the PATCH needs to clear it.
	var description *string
	if !data.Description.IsNull() && !data.Description.IsUnknown() {
		value := data.Description.ValueString()
		description = &value
	}

	return webclient.FlinkClusterRequest{
		OwnerGroupId:       data.Owners.ValueString(),
		AuthorizedGroupIds: authorizedGroupIdsForRequest(data.AuthorizedGroups),
		Name:               data.Name.ValueString(),
		Description:        description,
		Url:                data.Url.ValueString(),
		Workspace:          data.Workspace.ValueString(),
		Namespace:          data.Namespace.ValueString(),
		DeploymentTarget:   data.DeploymentTarget.ValueString(),
		ApiToken:           data.ApiToken.ValueString(),
		SchemaRegistries:   schemaRegistriesForRequest(data.SchemaRegistries),
	}
}

// updateFlinkClusterRequestFromData leaves the API token out while it is unchanged, which keeps the stored
// one. Platform Manager takes a token that is sent as a change, and only a Platform Admin may make that.
func updateFlinkClusterRequestFromData(plan, state *FlinkClusterResourceData) webclient.FlinkClusterRequest {
	request := createFlinkClusterRequestFromData(plan)
	if plan.ApiToken.Equal(state.ApiToken) {
		request.ApiToken = ""
	}
	return request
}

func mapOwnerToData(data *FlinkClusterResourceData, flinkCluster *webclient.FlinkClusterResponse) {
	if flinkCluster.OwnerGroupId == "" {
		data.Owners = types.StringNull()
		return
	}
	data.Owners = types.StringValue(flinkCluster.OwnerGroupId)
}

func mapFlinkClusterResponseToData(data *FlinkClusterResourceData, flinkCluster *webclient.FlinkClusterResponse) {
	data.Id = types.StringValue(flinkCluster.Uid)
	data.Name = types.StringValue(flinkCluster.Name)
	data.Url = types.StringValue(flinkCluster.Url)
	data.Workspace = types.StringValue(flinkCluster.Workspace)
	data.Namespace = types.StringValue(flinkCluster.Namespace)
	data.DeploymentTarget = types.StringValue(flinkCluster.DeploymentTarget)
	data.SchemaRegistries = schemaRegistriesToList(flinkCluster.SchemaRegistries)
	mapOwnerToData(data, flinkCluster)
	data.AuthorizedGroups = authorizedGroupsToSet(flinkCluster.AuthorizedGroups)

	if flinkCluster.Description == "" {
		data.Description = types.StringNull()
	} else {
		data.Description = types.StringValue(flinkCluster.Description)
	}
}
