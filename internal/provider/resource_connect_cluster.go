package provider

import (
	webclient "axual-webclient"
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Limits from CreateConnectClusterRequest in Platform Manager.
const (
	connectClusterNameMaxLength        = 255
	connectClusterDescriptionMaxLength = 255
	connectClusterUrlMaxLength         = 255
	// The other text columns of the connect_cluster table are VARCHAR(255) too, with no check in the request.
	connectClusterFieldMaxLength   = 255
	connectApiNoAuth               = "NO_AUTH"
	connectApiBasicAuth            = "BASIC_AUTH"
	connectVaultDefaultApprolePath = "approle"
)

// The Kafka Connect cluster API is in Platform Manager 16.0.0 and later.
const connectClusterMajor, connectClusterMinor = 16, 0

var connectClusterNamePattern = regexp.MustCompile(`^[a-z0-9-]+$`)
var httpUrlPattern = regexp.MustCompile(`^https?://\S+$`)

// Platform Manager returns the Vault path without a leading or trailing "/".
var vaultPathPattern = regexp.MustCompile(`^[^/](.*[^/])?$`)

var _ resource.Resource = &connectClusterResource{}
var _ resource.ResourceWithImportState = &connectClusterResource{}
var _ resource.ResourceWithModifyPlan = &connectClusterResource{}
var _ resource.ResourceWithValidateConfig = &connectClusterResource{}
var _ resource.ResourceWithIdentity = &connectClusterResource{}

func NewConnectClusterResource(provider AxualProvider) resource.Resource {
	return &connectClusterResource{provider: provider}
}

type connectClusterResource struct {
	provider AxualProvider
}

type connectClusterData struct {
	Id                 types.String `tfsdk:"id"`
	InstanceId         types.String `tfsdk:"instance_id"`
	ClusterId          types.String `tfsdk:"cluster_id"`
	Name               types.String `tfsdk:"name"`
	Description        types.String `tfsdk:"description"`
	ConnectUrl         types.String `tfsdk:"connect_url"`
	AuthMethod         types.String `tfsdk:"auth_method"`
	OwnerGroupId       types.String `tfsdk:"owner_group_id"`
	AuthorizedGroupIds types.Set    `tfsdk:"authorized_group_ids"`
	LogViewerUrl       types.String `tfsdk:"log_viewer_url"`
	ConnectApi         types.Object `tfsdk:"connect_api"`
	Vault              types.Object `tfsdk:"vault"`
}

type connectApiData struct {
	Authentication types.String `tfsdk:"authentication"`
	Username       types.String `tfsdk:"username"`
	Password       types.String `tfsdk:"password"`
	Truststore     types.String `tfsdk:"truststore"`
}

type connectVaultData struct {
	Url         types.String `tfsdk:"url"`
	Path        types.String `tfsdk:"path"`
	ApprolePath types.String `tfsdk:"approle_path"`
	Namespace   types.String `tfsdk:"namespace"`
	RoleId      types.String `tfsdk:"role_id"`
	SecretId    types.String `tfsdk:"secret_id"`
}

type connectClusterIdentity struct {
	InstanceId types.String `tfsdk:"instance_id"`
	ClusterId  types.String `tfsdk:"cluster_id"`
	Id         types.String `tfsdk:"id"`
}

func connectApiAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"authentication": types.StringType,
		"username":       types.StringType,
		"password":       types.StringType,
		"truststore":     types.StringType,
	}
}

func connectVaultAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"url":          types.StringType,
		"path":         types.StringType,
		"approle_path": types.StringType,
		"namespace":    types.StringType,
		"role_id":      types.StringType,
		"secret_id":    types.StringType,
	}
}

func (r *connectClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_connect_cluster"
}

func (r *connectClusterResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	noAuth := types.ObjectValueMust(connectApiAttrTypes(), map[string]attr.Value{
		"authentication": types.StringValue(connectApiNoAuth),
		"username":       types.StringNull(),
		"password":       types.StringNull(),
		"truststore":     types.StringNull(),
	})
	urlValidators := []validator.String{
		stringvalidator.LengthAtMost(connectClusterUrlMaxLength),
		stringvalidator.RegexMatches(httpUrlPattern, "must be an http or https URL"),
	}

	resp.Schema = schema.Schema{
		MarkdownDescription: "Registers a Kafka Connect cluster on an Instance-Cluster, so Connector applications can be deployed to it " +
			"with `axual_application_deployment` and `target_id = axual_connect_cluster.<name>.id`. Only a Platform Admin can register a " +
			"Kafka Connect cluster (a Tenant Admin on Platform Manager 16.0.x). Platform Manager checks the Connect URL, the Vault login and the log viewer before it saves, and " +
			"reads the plugins of the cluster after it is registered. Needs Platform Manager 16.0.0 or later.\n\n" +
			"Platform Manager never returns the Vault `role_id` and `secret_id` and the Connect API `password`. Terraform keeps the " +
			"values from your configuration in the state, so a change made outside Terraform is not seen.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The unique identifier of the Kafka Connect cluster. Use it as `target_id` of an `axual_application_deployment`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"instance_id": schema.StringAttribute{
				MarkdownDescription: "The Uid of the Instance the Kafka Connect cluster belongs to. Changing it registers a new Kafka Connect cluster.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"cluster_id": schema.StringAttribute{
				MarkdownDescription: "The Uid of the Cluster the Kafka Connect cluster belongs to. The Cluster must be one of the Instance's clusters. Changing it registers a new Kafka Connect cluster.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the Kafka Connect cluster: lower case letters, digits and hyphens, at most 255 characters, unique in the tenant. " +
					"Platform Manager does not allow a rename, so changing the name removes the Kafka Connect cluster and registers it again.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, connectClusterNameMaxLength),
					stringvalidator.RegexMatches(connectClusterNamePattern, "must be lower case letters, digits and hyphens only"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "A short description of the Kafka Connect cluster. At most 255 characters.",
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, connectClusterDescriptionMaxLength)},
			},
			"connect_url": schema.StringAttribute{
				MarkdownDescription: "The base URL of the Kafka Connect REST API, for example `https://connect.example.com:8083`. Platform Manager must be able to reach it.",
				Required:            true,
				Validators:          urlValidators,
			},
			"auth_method": schema.StringAttribute{
				MarkdownDescription: "How every connector on this cluster logs in to Kafka: `MTLS` or `SASL_SCRAM`. A Connector deployment on an `MTLS` cluster needs an " +
					"`axual_application_principal`, one on a `SASL_SCRAM` cluster an `axual_application_credential` with `SCRAM_SHA_512`.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf("MTLS", "SASL_SCRAM")},
			},
			"owner_group_id": schema.StringAttribute{
				MarkdownDescription: "The id of the Group that owns the registration, for example `axual_group.platform_team.id`. Members of the owner Group can edit it. " +
					"Owning it does not allow deploying to it: add the Group to `authorized_group_ids` for that.",
				Required: true,
			},
			"authorized_group_ids": schema.SetAttribute{
				MarkdownDescription: "The ids of the Groups that may deploy connectors to this Kafka Connect cluster. Leave it out to keep the Groups the cluster has; " +
					"`authorized_group_ids = []` removes all of them. Platform Manager does not remove a Group while a connector of that Group is running on this cluster " +
					"(before Platform Manager 17.0.0, on any cluster).",
				ElementType:   types.StringType,
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"log_viewer_url": schema.StringAttribute{
				MarkdownDescription: "The address of the provisioner that serves the logs of this cluster. Platform Manager checks it before it saves.",
				Optional:            true,
				Validators:          urlValidators,
			},
			"connect_api": schema.SingleNestedAttribute{
				MarkdownDescription: "How Platform Manager logs in to the Kafka Connect REST API. Leave it out for a REST API without a login.",
				Optional:            true,
				Computed:            true,
				Default:             objectdefault.StaticValue(noAuth),
				Attributes: map[string]schema.Attribute{
					"authentication": schema.StringAttribute{
						MarkdownDescription: "`NO_AUTH` (the default) or `BASIC_AUTH`. `BASIC_AUTH` needs `username` and `password`.",
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString(connectApiNoAuth),
						Validators:          []validator.String{stringvalidator.OneOf(connectApiNoAuth, connectApiBasicAuth)},
					},
					"username": schema.StringAttribute{
						MarkdownDescription: "The user name for `BASIC_AUTH`. At most 255 characters.",
						Optional:            true,
						Validators:          []validator.String{stringvalidator.LengthBetween(1, connectClusterFieldMaxLength)},
					},
					"password": schema.StringAttribute{
						MarkdownDescription: "The password for `BASIC_AUTH`. Platform Manager stores it in Vault and never returns it.",
						Optional:            true,
						Sensitive:           true,
					},
					"truststore": schema.StringAttribute{
						MarkdownDescription: "The CA certificates in PEM format that Platform Manager trusts for an `https` `connect_url`.",
						Optional:            true,
						Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
					},
				},
			},
			"vault": schema.SingleNestedAttribute{
				MarkdownDescription: "The Vault where the Connect workers read the secrets of the connectors, and the AppRole login that Platform Manager uses to write them there. " +
					"The AppRole and its policy are not managed by this resource. The `hashicorp/vault` provider can make them.",
				Required: true,
				Attributes: map[string]schema.Attribute{
					"url": schema.StringAttribute{
						MarkdownDescription: "The URL of the Vault, for example `https://vault.example.com:8200`. At most 255 characters.",
						Required:            true,
						Validators:          urlValidators,
					},
					"path": schema.StringAttribute{
						MarkdownDescription: "The path where Platform Manager writes the connector secrets of this cluster, for example `kafka-connect`. It is a path inside the KV version 2 secrets engine that the Platform Manager operator configured (for example `connector-auth`), not a secrets engine of its own. At most 255 characters, with no `/` at the start or the end.",
						Required:            true,
						Validators: []validator.String{
							stringvalidator.LengthBetween(1, connectClusterFieldMaxLength),
							stringvalidator.RegexMatches(vaultPathPattern, "must not start or end with /"),
						},
					},
					"approle_path": schema.StringAttribute{
						MarkdownDescription: "The path where the AppRole auth method is enabled. Default `approle`. At most 255 characters.",
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString(connectVaultDefaultApprolePath),
						Validators:          []validator.String{stringvalidator.LengthBetween(1, connectClusterFieldMaxLength)},
					},
					"namespace": schema.StringAttribute{
						MarkdownDescription: "The Vault namespace, for Vault Enterprise or HCP Vault. At most 255 characters.",
						Optional:            true,
						Validators:          []validator.String{stringvalidator.LengthBetween(1, connectClusterFieldMaxLength)},
					},
					"role_id": schema.StringAttribute{
						MarkdownDescription: "The role id of the AppRole. Platform Manager never returns it. A change is sent together with `secret_id`.",
						Required:            true,
						Sensitive:           true,
					},
					"secret_id": schema.StringAttribute{
						MarkdownDescription: "The secret id of the AppRole. Platform Manager never returns it. A change is sent together with `role_id`.",
						Required:            true,
						Sensitive:           true,
					},
				},
			},
		},
	}
}

func (r *connectClusterResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = identityschema.Schema{
		Attributes: map[string]identityschema.Attribute{
			"instance_id": identityschema.StringAttribute{RequiredForImport: true, Description: "The Uid of the Instance."},
			"cluster_id":  identityschema.StringAttribute{RequiredForImport: true, Description: "The Uid of the Cluster."},
			"id":          identityschema.StringAttribute{RequiredForImport: true, Description: "The id of the Kafka Connect cluster."},
		},
	}
}

// ValidateConfig checks the Connect API login at plan time, as Platform Manager does when it saves.
func (r *connectClusterResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var api types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("connect_api"), &api)...)
	if resp.Diagnostics.HasError() || api.IsNull() || api.IsUnknown() {
		return
	}
	var data connectApiData
	resp.Diagnostics.Append(api.As(ctx, &data, basetypes.ObjectAsOptions{})...)
	if resp.Diagnostics.HasError() || data.Authentication.IsUnknown() {
		return
	}
	if data.Authentication.ValueString() == connectApiBasicAuth {
		for name, value := range map[string]types.String{"username": data.Username, "password": data.Password} {
			if value.IsNull() || (!value.IsUnknown() && strings.TrimSpace(value.ValueString()) == "") {
				resp.Diagnostics.AddAttributeError(path.Root("connect_api").AtName(name), "Missing "+name,
					fmt.Sprintf("Set connect_api.%s when connect_api.authentication is BASIC_AUTH.", name))
			}
		}
		return
	}
	if !data.Password.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("connect_api").AtName("password"), "Password without BASIC_AUTH",
			"connect_api.password is only used with authentication = \"BASIC_AUTH\". Remove it, or set the authentication.")
	}
}

// ModifyPlan stops a create or change on a Platform Manager before 16.0.0, which has no Kafka Connect
// clusters. A destroy and a plan without changes are not checked.
func (r *connectClusterResource) ModifyPlan(_ context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.provider.client == nil {
		return
	}
	if !req.State.Raw.IsNull() && req.Plan.Raw.Equal(req.State.Raw) {
		return
	}
	version, err := r.provider.client.GetPlatformVersion()
	requirePlatformVersion(&resp.Diagnostics, version, err, path.Root("name"), "axual_connect_cluster",
		connectClusterMajor, connectClusterMinor, "It has no Kafka Connect clusters.")
}

func (r *connectClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data connectClusterData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	api, vault := connectClusterParts(ctx, &data, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	created, err := r.provider.client.CreateConnectCluster(data.InstanceId.ValueString(), data.ClusterId.ValueString(),
		createConnectClusterRequest(&data, api, vault))
	if err != nil {
		resp.Diagnostics.AddError("Unable to register the Kafka Connect cluster", err.Error())
		return
	}
	data.Id = types.StringValue(created.Id)
	tflog.Info(ctx, "registered Kafka Connect cluster", map[string]any{"id": created.Id})

	connectCluster, err := r.provider.client.GetConnectCluster(data.InstanceId.ValueString(), data.ClusterId.ValueString(), created.Id)
	if err != nil {
		// Save what is known, so the next apply reads or replaces the cluster instead of losing it.
		if data.AuthorizedGroupIds.IsUnknown() {
			data.AuthorizedGroupIds = types.SetValueMust(types.StringType, nil)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
		setConnectClusterIdentity(ctx, &data, resp.Identity, &resp.Diagnostics)
		resp.Diagnostics.AddError("Unable to read the Kafka Connect cluster after it was registered", err.Error())
		return
	}
	mapConnectClusterToData(ctx, &data, connectCluster, api, vault, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	setConnectClusterIdentity(ctx, &data, resp.Identity, &resp.Diagnostics)
}

func (r *connectClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data connectClusterData
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	api, vault := connectClusterParts(ctx, &data, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	connectCluster, err := r.provider.client.GetConnectCluster(data.InstanceId.ValueString(), data.ClusterId.ValueString(), data.Id.ValueString())
	if err != nil {
		if isGone(err) {
			tflog.Warn(ctx, fmt.Sprintf("Kafka Connect cluster %s not found, removing it from the state", data.Id.ValueString()))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read the Kafka Connect cluster", err.Error())
		return
	}
	mapConnectClusterToData(ctx, &data, connectCluster, api, vault, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	setConnectClusterIdentity(ctx, &data, resp.Identity, &resp.Diagnostics)
}

func (r *connectClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state connectClusterData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	planApi, planVault := connectClusterParts(ctx, &plan, &resp.Diagnostics)
	stateApi, stateVault := connectClusterParts(ctx, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	instanceId, clusterId, id := plan.InstanceId.ValueString(), plan.ClusterId.ValueString(), state.Id.ValueString()
	patch := connectClusterPatch(&plan, &state, planApi, stateApi, planVault, stateVault)
	var connectCluster *webclient.ConnectClusterResponse
	var err error
	if len(patch) == 0 {
		connectCluster, err = r.provider.client.GetConnectCluster(instanceId, clusterId, id)
	} else {
		tflog.Info(ctx, "updating Kafka Connect cluster", map[string]any{"id": id, "fields": patchKeys(patch)})
		connectCluster, err = r.provider.client.UpdateConnectCluster(instanceId, clusterId, id, patch)
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to update the Kafka Connect cluster", err.Error())
		return
	}
	plan.Id = state.Id
	mapConnectClusterToData(ctx, &plan, connectCluster, planApi, planVault, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	setConnectClusterIdentity(ctx, &plan, resp.Identity, &resp.Diagnostics)
}

func (r *connectClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data connectClusterData
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := ignoreGone(r.provider.client.DeleteConnectCluster(data.InstanceId.ValueString(), data.ClusterId.ValueString(), data.Id.ValueString()))
	if err != nil {
		resp.Diagnostics.AddError("Unable to remove the Kafka Connect cluster", err.Error())
	}
}

// ImportState takes "instance_id/cluster_id/id" or "instance_id/cluster_id/name". "name:<name>" as the last
// part always looks up by name. Without the prefix the last part is tried as an id first.
func (r *connectClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var instanceId, clusterId, key string
	if req.ID == "" && req.Identity != nil {
		var identity connectClusterIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identity)...)
		if resp.Diagnostics.HasError() {
			return
		}
		instanceId, clusterId, key = identity.InstanceId.ValueString(), identity.ClusterId.ValueString(), identity.Id.ValueString()
	} else {
		parts := strings.Split(req.ID, "/")
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
			resp.Diagnostics.AddError("Unexpected import identifier",
				fmt.Sprintf("Expected instance_id/cluster_id/id or instance_id/cluster_id/name, got %q.", req.ID))
			return
		}
		instanceId, clusterId, key = parts[0], parts[1], parts[2]
	}

	id, err := r.resolveConnectClusterID(instanceId, clusterId, key)
	if err != nil {
		resp.Diagnostics.AddError("Unable to import the Kafka Connect cluster", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("instance_id"), instanceId)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster_id"), clusterId)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	if resp.Identity != nil && !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.Identity.Set(ctx, connectClusterIdentity{
			InstanceId: types.StringValue(instanceId), ClusterId: types.StringValue(clusterId), Id: types.StringValue(id),
		})...)
	}
}

// resolveConnectClusterID returns the id of the Kafka Connect cluster that key names: an id, a name, or
// "name:<name>".
func (r *connectClusterResource) resolveConnectClusterID(instanceId, clusterId, key string) (string, error) {
	name, byName := strings.CutPrefix(key, importByNamePrefix)
	if !byName {
		if _, err := r.provider.client.GetConnectCluster(instanceId, clusterId, key); err == nil {
			return key, nil
		} else if !errors.Is(err, webclient.NotFoundError) {
			return "", err
		}
	}
	found, err := r.provider.client.FindConnectClusterByName(instanceId, clusterId, name)
	if errors.Is(err, webclient.NotFoundError) {
		return "", fmt.Errorf("no Kafka Connect cluster with id or name %q on instance %q cluster %q", name, instanceId, clusterId)
	}
	if err != nil {
		return "", err
	}
	return found.Id, nil
}

func setConnectClusterIdentity(ctx context.Context, data *connectClusterData, identity *tfsdk.ResourceIdentity, diags *diag.Diagnostics) {
	if identity == nil || diags.HasError() || !known(data.Id) {
		return
	}
	diags.Append(identity.Set(ctx, connectClusterIdentity{InstanceId: data.InstanceId, ClusterId: data.ClusterId, Id: data.Id})...)
}

// connectClusterParts reads the nested objects. A null object (after an import) gives null fields.
func connectClusterParts(ctx context.Context, data *connectClusterData, diags *diag.Diagnostics) (connectApiData, connectVaultData) {
	api := connectApiData{Authentication: types.StringNull(), Username: types.StringNull(), Password: types.StringNull(), Truststore: types.StringNull()}
	vault := connectVaultData{Url: types.StringNull(), Path: types.StringNull(), ApprolePath: types.StringNull(),
		Namespace: types.StringNull(), RoleId: types.StringNull(), SecretId: types.StringNull()}
	if !data.ConnectApi.IsNull() && !data.ConnectApi.IsUnknown() {
		diags.Append(data.ConnectApi.As(ctx, &api, basetypes.ObjectAsOptions{})...)
	}
	if !data.Vault.IsNull() && !data.Vault.IsUnknown() {
		diags.Append(data.Vault.As(ctx, &vault, basetypes.ObjectAsOptions{})...)
	}
	return api, vault
}

func createConnectClusterRequest(data *connectClusterData, api connectApiData, vault connectVaultData) webclient.ConnectClusterCreateRequest {
	request := webclient.ConnectClusterCreateRequest{
		Name:                      data.Name.ValueString(),
		Description:               data.Description.ValueString(),
		ConnectUrl:                data.ConnectUrl.ValueString(),
		ConnectApiAuthentication:  api.Authentication.ValueString(),
		ConnectApiUsername:        api.Username.ValueString(),
		ConnectApiPassword:        api.Password.ValueString(),
		ConnectApiTruststore:      api.Truststore.ValueString(),
		AuthMethod:                data.AuthMethod.ValueString(),
		OwnerGroupId:              data.OwnerGroupId.ValueString(),
		ConnectorVaultUrl:         vault.Url.ValueString(),
		ConnectorVaultPath:        vault.Path.ValueString(),
		ConnectorVaultApprolePath: vault.ApprolePath.ValueString(),
		ConnectorVaultNamespace:   vault.Namespace.ValueString(),
		LogViewerUrl:              data.LogViewerUrl.ValueString(),
		RoleId:                    vault.RoleId.ValueString(),
		SecretId:                  vault.SecretId.ValueString(),
	}
	if request.ConnectApiAuthentication == "" {
		request.ConnectApiAuthentication = connectApiNoAuth
	}
	if !data.AuthorizedGroupIds.IsNull() && !data.AuthorizedGroupIds.IsUnknown() {
		request.AuthorizedGroupIds = setStrings(data.AuthorizedGroupIds)
	}
	return request
}

// connectClusterPatch returns the PATCH body: only the fields that differ between plan and state.
// A removed optional value is sent as null, which clears it. A required field is never null in the
// plan, so it is never sent as null. Platform Manager wants the role id and secret id together, and the
// user name and password together with authentication = BASIC_AUTH.
func connectClusterPatch(plan, state *connectClusterData, planApi, stateApi connectApiData, planVault, stateVault connectVaultData) map[string]any {
	patch := map[string]any{}
	set := func(key string, planValue, stateValue types.String) {
		if !planValue.Equal(stateValue) {
			patch[key] = nullableString(planValue)
		}
	}
	set("description", plan.Description, state.Description)
	set("connectUrl", plan.ConnectUrl, state.ConnectUrl)
	set("authMethod", plan.AuthMethod, state.AuthMethod)
	set("ownerGroupId", plan.OwnerGroupId, state.OwnerGroupId)
	set("logViewerUrl", plan.LogViewerUrl, state.LogViewerUrl)
	if !plan.AuthorizedGroupIds.IsUnknown() && !plan.AuthorizedGroupIds.IsNull() && !plan.AuthorizedGroupIds.Equal(state.AuthorizedGroupIds) {
		patch["authorizedGroupIds"] = setStrings(plan.AuthorizedGroupIds)
	}

	set("connectApiAuthentication", planApi.Authentication, stateApi.Authentication)
	set("connectApiUsername", planApi.Username, stateApi.Username)
	set("connectApiPassword", planApi.Password, stateApi.Password)
	set("connectApiTruststore", planApi.Truststore, stateApi.Truststore)
	if _, changed := patch["connectApiAuthentication"]; changed && planApi.Authentication.ValueString() == connectApiBasicAuth {
		patch["connectApiUsername"] = nullableString(planApi.Username)
		patch["connectApiPassword"] = nullableString(planApi.Password)
	}

	set("connectorVaultUrl", planVault.Url, stateVault.Url)
	set("connectorVaultPath", planVault.Path, stateVault.Path)
	set("connectorVaultApprolePath", planVault.ApprolePath, stateVault.ApprolePath)
	set("connectorVaultNamespace", planVault.Namespace, stateVault.Namespace)
	if !planVault.RoleId.Equal(stateVault.RoleId) || !planVault.SecretId.Equal(stateVault.SecretId) {
		patch["roleId"] = nullableString(planVault.RoleId)
		patch["secretId"] = nullableString(planVault.SecretId)
	}
	return patch
}

// mapConnectClusterToData writes the answer of Platform Manager into data. The secrets come from api and
// vault, the values of the plan or the state, because Platform Manager never returns them.
func mapConnectClusterToData(ctx context.Context, data *connectClusterData, connectCluster *webclient.ConnectClusterResponse,
	api connectApiData, vault connectVaultData, diags *diag.Diagnostics) {
	data.Id = types.StringValue(connectCluster.Id)
	data.Name = types.StringValue(connectCluster.Name)
	data.Description = stringOrNull(connectCluster.Description)
	data.ConnectUrl = types.StringValue(connectCluster.ConnectUrl)
	data.AuthMethod = types.StringValue(connectCluster.AuthMethod)
	data.OwnerGroupId = types.StringValue(connectCluster.OwnerGroupId)
	data.LogViewerUrl = stringOrNull(connectCluster.LogViewerUrl)

	ids := make([]attr.Value, 0, len(connectCluster.AuthorizedGroups))
	for _, group := range connectCluster.AuthorizedGroups {
		ids = append(ids, types.StringValue(group.Id))
	}
	data.AuthorizedGroupIds = types.SetValueMust(types.StringType, ids)

	authentication := connectCluster.ConnectApiAuthentication
	if authentication == "" {
		authentication = connectApiNoAuth
	}
	password := api.Password
	if password.IsUnknown() || authentication != connectApiBasicAuth {
		password = types.StringNull()
	}
	connectApi, d := types.ObjectValueFrom(ctx, connectApiAttrTypes(), connectApiData{
		Authentication: types.StringValue(authentication),
		Username:       stringOrNull(connectCluster.ConnectApiUsername),
		Password:       password,
		Truststore:     stringOrNull(connectCluster.ConnectApiTruststore),
	})
	diags.Append(d...)
	data.ConnectApi = connectApi

	approlePath := connectCluster.VaultConfig.ConnectorVaultApprolePath
	if approlePath == "" {
		approlePath = connectVaultDefaultApprolePath
	}
	vaultObject, d := types.ObjectValueFrom(ctx, connectVaultAttrTypes(), connectVaultData{
		Url:         types.StringValue(connectCluster.VaultConfig.ConnectorVaultUrl),
		Path:        types.StringValue(connectCluster.VaultConfig.ConnectorVaultPath),
		ApprolePath: types.StringValue(approlePath),
		Namespace:   stringOrNull(connectCluster.VaultConfig.ConnectorVaultNamespace),
		RoleId:      knownOrNull(vault.RoleId),
		SecretId:    knownOrNull(vault.SecretId),
	})
	diags.Append(d...)
	data.Vault = vaultObject
}

func knownOrNull(value types.String) types.String {
	if value.IsUnknown() {
		return types.StringNull()
	}
	return value
}

func nullableString(value types.String) any {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	return value.ValueString()
}

func setStrings(set types.Set) []string {
	out := make([]string, 0, len(set.Elements()))
	for _, element := range set.Elements() {
		if value, ok := element.(types.String); ok {
			out = append(out, value.ValueString())
		}
	}
	return out
}

func patchKeys(patch map[string]any) []string {
	keys := make([]string, 0, len(patch))
	for key := range patch {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
