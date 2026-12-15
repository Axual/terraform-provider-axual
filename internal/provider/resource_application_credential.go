package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &applicationCredentialResource{}
var _ resource.ResourceWithImportState = &applicationCredentialResource{}
var _ resource.ResourceWithModifyPlan = &applicationCredentialResource{}

func NewApplicationCredentialResource(provider AxualProvider) resource.Resource {
	return &applicationCredentialResource{
		provider: provider,
	}
}

type applicationCredentialResource struct {
	provider AxualProvider
}

type ApplicationCredentialResponse struct {
	AuthData authData `json:"auth_data"`
}

type authData struct {
	Password string `json:"password"`
	Provider string `json:"provider"`
	Clusters string `json:"clusters"`
	UserName string `json:"username"`
}

type applicationCredentialResourceData struct {
	Id            types.String   `tfsdk:"id"`
	ApplicationId types.String   `tfsdk:"application"`
	EnvironmentId types.String   `tfsdk:"environment"`
	Target        types.String   `tfsdk:"target"`
	UserName      types.String   `tfsdk:"username"`
	Password      types.String   `tfsdk:"password"`
	Clusters      types.String   `tfsdk:"clusters"`
	Description   types.String   `tfsdk:"description"`
	AuthProvider  types.String   `tfsdk:"auth_provider"`
	Types         []types.String `tfsdk:"types"`
	// ApplicationDeployment only orders resources (a link); it is not sent.
	ApplicationDeployment types.String `tfsdk:"application_deployment"`
}

func (r *applicationCredentialResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_credential"
	// Read finds the credential by username, application and environment. A Schema Registry credential
	// generated again outside Terraform keeps its username and comes back with a new ID.
	resp.ResourceBehavior.MutableIdentity = true
}

func (r *applicationCredentialResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "An Application Credential is a security credential (SASL) that uniquely authenticates an Application in an Environment. Read more: https://docs.axual.io/axual/2026.1/self-service/application-management.html#configuring-application-securityauthentication",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Application Credential Id",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"application": schema.StringAttribute{
				MarkdownDescription: "A valid Id of an existing application",
				Required:            true,
			},
			"environment": schema.StringAttribute{
				MarkdownDescription: "A valid Id of an existing environment",
				Required:            true,
			},
			"username": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Username associated with the credentials",
			},
			"password": schema.StringAttribute{
				Computed:            true,
				Sensitive:           true, // hide password
				MarkdownDescription: "Password for the credentials. This value is sensitive and will not be printed in terraform apply output.",
			},
			"target": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "What the credential is for: `KAFKA` (a SASL/SCRAM user on the Kafka cluster) or `SCHEMA_REGISTRY` (a Basic-Auth client of the schema registry; needs an Apicurio schema registry with Keycloak on the instance). A change fails at apply; replace the resource instead.",
				Validators: []validator.String{
					stringvalidator.OneOf("KAFKA", "SCHEMA_REGISTRY"),
				},
			},
			"description": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Description information for the credentials.",
			},
			"clusters": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Cluster information for the credentials.",
			},
			"auth_provider": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The authentication provider (e.g., Apache Kafka, Schema Registry).",
			},
			"types": schema.ListAttribute{
				MarkdownDescription: "List of authentication types.",
				Computed:            true,
				ElementType:         types.StringType,
			},
			"application_deployment": linkAttribute("The `axual_application_deployment.<name>.id` of this application and environment. " +
				"Terraform then creates the credential after the deployment: a Kafka Connect application needs its deployment first " +
				"(Platform Manager answers \"Select a target Kafka Connect cluster first.\"). A change is an in-place update. " +
				"Don't set it when that deployment has `access_grants` with a grant that links this credential: that is a cycle."),
		},
	}
}

func (r *applicationCredentialResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data applicationCredentialResourceData
	diags := req.Config.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}
	r.checkLinks(data, applicationCredentialResourceData{}, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	applicationCredentialCreateRequest, err := createApplicationCredentialRequestFromData(ctx, &data)
	if err != nil {
		resp.Diagnostics.AddError("Error creating CREATE request struct for application credential resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	tflog.Info(ctx, fmt.Sprintf("Create application credential request %+v", applicationCredentialCreateRequest))
	applicationCredential, err := r.provider.client.CreateApplicationCredential(applicationCredentialCreateRequest)

	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for application credential resource", withOrderingHint(fmt.Sprintf("Error message: %s %s", applicationCredential, err)))
		return
	}

	data.UserName = types.StringValue(applicationCredential.AuthData.Username)
	data.Password = types.StringValue(applicationCredential.AuthData.Password) // Will be stored but not printed
	data.Clusters = types.StringValue(applicationCredential.AuthData.Clusters)
	data.AuthProvider = types.StringValue(applicationCredential.AuthData.Provider)

	// The Create API response does not include the credential ID.
	// Look up the newly created credential by application+environment and match by username to populate the ID.
	credentials, err := r.provider.client.FindApplicationCredentialByApplicationAndEnvironment(data.ApplicationId.ValueString(), data.EnvironmentId.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error looking up credential ID after creation", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	for _, cred := range credentials {
		if cred.Username == applicationCredential.AuthData.Username {
			data.Id = types.StringValue(cred.ID)
			data.Description = types.StringValue(cred.Description)
			data.Types = convertAuthTypeListToTypesStringList(cred.Types)
			break
		}
	}

	tflog.Trace(ctx, "Created an application credential resource")
	tflog.Info(ctx, "Saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *applicationCredentialResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data applicationCredentialResourceData
	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Import mode: only the credential ID is in state (from ImportStatePassthroughID).
	// Use GET /application_credentials/{uid} to read the full credential.
	if data.ApplicationId.ValueString() == "" {
		tflog.Info(ctx, "Import mode: reading credential by ID")
		credential, err := r.provider.client.ReadApplicationCredential(data.Id.ValueString())
		if err != nil {
			// The API answers a nonexistent id with a 400 ("... converted to null"), not a 404. Any other
			// 400 is a real error, so the status alone is not enough; a 404 is handled for when the API is fixed.
			if errors.Is(err, webclient.NotFoundError) || strings.Contains(err.Error(), "converted to null") {
				resp.Diagnostics.AddError(
					"Application Credential Not Found",
					fmt.Sprintf("Application Credential with ID: %s not found.", data.Id.ValueString()),
				)
				return
			}
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read application credential, got error: %s", err))
			return
		}

		mapApplicationCredentialResponseToData(ctx, &data, credential)

		tflog.Info(ctx, "Saving imported credential to state")
		diags = resp.State.Set(ctx, &data)
		resp.Diagnostics.Append(diags...)
		return
	}

	credentials, err := r.provider.client.FindApplicationCredentialByApplicationAndEnvironment(data.ApplicationId.ValueString(), data.EnvironmentId.ValueString())

	if err != nil {
		resp.Diagnostics.AddError("Error querying for Application Credential for this application and environment", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	if len(credentials) == 0 {
		tflog.Info(ctx, "No credentials found, removing resource")
		resp.State.RemoveResource(ctx)
		return
	}

	tflog.Info(ctx, "Checking for matching credentials")
	var foundMatch bool
	var matchedCredential webclient.ApplicationCredentialFindByApplicationAndEnvironmentResponse

	for _, credential := range credentials {
		if credential.Username == data.UserName.ValueString() &&
			credential.Application.ID == data.ApplicationId.ValueString() &&
			credential.Environment.ID == data.EnvironmentId.ValueString() {
			tflog.Info(ctx, "Found matching credential, updating")
			matchedCredential = credential
			foundMatch = true
			break
		}
	}

	if !foundMatch {
		tflog.Info(ctx, "No matching credentials found, removing resource")
		resp.State.RemoveResource(ctx)
		return
	}

	// The warning about a password of a replaced credential repeats on every plan, until a new
	// credential replaces it, so an unattended apply does not hide it.
	stale := warnIfReplaced(&resp.Diagnostics, &data, &matchedCredential)
	flag, d := req.Private.GetKey(ctx, stalePasswordKey)
	resp.Diagnostics.Append(d...)
	if len(flag) > 0 && !stale {
		stale = true
		resp.Diagnostics.AddWarning("Application Credential password does not work",
			fmt.Sprintf("The password in the state belongs to a credential that Platform Manager replaced outside Terraform. "+
				"To get a new password through Terraform, replace this resource with terraform apply -replace. "+
				"To keep the current credential instead, remove this resource from the state and import it again by its ID %s.", matchedCredential.ID))
	}
	if stale && resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, stalePasswordKey, []byte("true"))...)
	}

	applicationCredentialJSON, err := json.MarshalIndent(credentials, "", "  ")
	tflog.Info(ctx, "Application Credential Data:", map[string]interface{}{
		"data": string(applicationCredentialJSON),
	})
	mapApplicationCredentialResponseToData(ctx, &data, &matchedCredential)

	tflog.Info(ctx, "Saving updated credential")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

// Update changes only application_deployment, which is not sent. The plan is not read as a whole:
// types can be unknown in it.
func (r *applicationCredentialResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state applicationCredentialResourceData
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	var app, env, target, link types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("application"), &app)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("environment"), &env)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("target"), &target)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("application_deployment"), &link)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !app.Equal(state.ApplicationId) || !env.Equal(state.EnvironmentId) || !target.Equal(state.Target) {
		resp.Diagnostics.AddError("Client Error", "API does not allow update of application credential. Please delete and recreate the resource.")
		return
	}
	plan := state
	plan.ApplicationDeployment = link
	r.checkLinks(plan, state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// checkLinksInPlan checks a new or changed link in the plan when the application and environment are known.
func (r *applicationCredentialResource) checkLinksInPlan(ctx context.Context, req resource.ModifyPlanRequest, diags *diag.Diagnostics) {
	// Attribute by attribute: types can be unknown in the plan, and a plain list can't hold that.
	var plan, state applicationCredentialResourceData
	diags.Append(req.Plan.GetAttribute(ctx, path.Root("application"), &plan.ApplicationId)...)
	diags.Append(req.Plan.GetAttribute(ctx, path.Root("environment"), &plan.EnvironmentId)...)
	diags.Append(req.Plan.GetAttribute(ctx, path.Root("application_deployment"), &plan.ApplicationDeployment)...)
	if !req.State.Raw.IsNull() {
		diags.Append(req.State.GetAttribute(ctx, path.Root("application_deployment"), &state.ApplicationDeployment)...)
	}
	if !diags.HasError() && ownersKnown(plan.ApplicationId, plan.EnvironmentId) {
		r.checkLinks(plan, state, diags)
	}
}

func (r *applicationCredentialResource) checkLinks(plan, state applicationCredentialResourceData, diags *diag.Diagnostics) {
	if id, ok := linkToCheck(plan.ApplicationDeployment, state.ApplicationDeployment); ok {
		checkDeploymentLink(r.provider, path.Root("application_deployment"), id, plan.ApplicationId.ValueString(), plan.EnvironmentId.ValueString(), diags)
	}
}

func (r *applicationCredentialResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data applicationCredentialResourceData
	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	var usernameConfig = webclient.NameConfig{
		Username: data.UserName.ValueString(),
	}

	applicationCredentialDeleteRequest := webclient.ApplicationCredentialDeleteRequest{
		ApplicationId: data.ApplicationId.ValueString(),
		EnvironmentId: data.EnvironmentId.ValueString(),
		Target:        data.Target.ValueString(),
		Configs:       usernameConfig,
	}

	err := ignoreGone(r.provider.client.DeleteApplicationCredential(applicationCredentialDeleteRequest))
	if err != nil {
		resp.Diagnostics.AddError("Client Error", withOrderingHint(fmt.Sprintf("Unable to delete application credential, got error: %s", err)))
		return
	}

}

func (r *applicationCredentialResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// stalePasswordKey marks, in the private state, a password that belongs to a replaced credential.
const stalePasswordKey = "stale_password"

// warnIfReplaced warns when Platform Manager replaced the credential in the state with a new one of the
// same username. Platform Manager keeps one Schema Registry credential per application and environment,
// so generating it again replaces it and gives it a new password. It reports whether the password in
// the state no longer works.
func warnIfReplaced(diags *diag.Diagnostics, data *applicationCredentialResourceData, found *webclient.ApplicationCredentialFindByApplicationAndEnvironmentResponse) bool {
	previous := data.Id.ValueString()
	if previous == "" || previous == found.ID {
		return false
	}
	detail := fmt.Sprintf("Platform Manager replaced credential %s with %s, which has the same username %s. "+
		"This happens when the Schema Registry credential of the application is generated again, for example in the Self-Service UI. "+
		"The state now follows the new credential.", previous, found.ID, found.Username)
	if data.Password.ValueString() != "" {
		detail += " The password in the state belongs to the old credential and does not work any more. " +
			"To get a new password through Terraform, replace this resource with terraform apply -replace."
	}
	diags.AddWarning("Application Credential replaced outside Terraform", detail)
	return data.Password.ValueString() != ""
}

func createApplicationCredentialRequestFromData(ctx context.Context, data *applicationCredentialResourceData) (webclient.ApplicationCredentialCreateRequest, error) {
	rawEnvironmentId, err := data.EnvironmentId.ToTerraformValue(ctx)
	if err != nil {
		return webclient.ApplicationCredentialCreateRequest{}, err
	}
	var environmentId string
	err = rawEnvironmentId.As(&environmentId)
	if err != nil {
		return webclient.ApplicationCredentialCreateRequest{}, err
	}

	rawApplicationId, err := data.ApplicationId.ToTerraformValue(ctx)
	if err != nil {
		return webclient.ApplicationCredentialCreateRequest{}, err
	}
	var applicationId string
	err = rawApplicationId.As(&applicationId)
	if err != nil {
		return webclient.ApplicationCredentialCreateRequest{}, err
	}

	applicationCredentialRequest := webclient.ApplicationCredentialCreateRequest{
		ApplicationId: applicationId,
		EnvironmentId: environmentId,
		Target:        data.Target.ValueString(),
	}

	return applicationCredentialRequest, err
}

func mapApplicationCredentialResponseToData(_ context.Context, data *applicationCredentialResourceData, applicationCredential *webclient.ApplicationCredentialFindByApplicationAndEnvironmentResponse) {
	data.Id = types.StringValue(applicationCredential.ID)
	data.ApplicationId = types.StringValue(applicationCredential.Application.ID)
	data.EnvironmentId = types.StringValue(applicationCredential.Environment.ID)
	data.Description = types.StringValue(applicationCredential.Description)
	data.UserName = types.StringValue(applicationCredential.Username)
	data.Types = convertAuthTypeListToTypesStringList(applicationCredential.Types)
	data.Clusters = types.StringValue(applicationCredential.Metadata.Clusters)

	// Derive target from types: the API does not persist the target field,
	// but we can infer it from the credential types.
	// A Schema Registry type -> SCHEMA_REGISTRY, otherwise -> KAFKA.
	data.Target = types.StringValue(deriveTargetFromTypes(applicationCredential.Types))
}

func convertAuthTypeListToTypesStringList(input []webclient.AuthType) []types.String {
	var result []types.String
	for _, v := range input {
		result = append(result, types.StringValue(v.Type))
	}
	return result
}

// deriveTargetFromTypes infers the target from credential types, the same way Platform Manager does
// (ApplicationCredential.targetResource()): a SCHEMA_REGISTRY_BASIC_AUTH or SCHEMA_REGISTRY_OAUTH type
// means SCHEMA_REGISTRY. Otherwise (e.g. SCRAM_SHA_512), the target is KAFKA. A delete with the wrong
// target answers 404, which Delete takes for an already deleted credential.
func deriveTargetFromTypes(authTypes []webclient.AuthType) string {
	for _, t := range authTypes {
		if t.Type == "SCHEMA_REGISTRY_BASIC_AUTH" || t.Type == "SCHEMA_REGISTRY_OAUTH" {
			return "SCHEMA_REGISTRY"
		}
	}
	return "KAFKA"
}

// ModifyPlan warns about a change of application, environment or target: Platform Manager cannot
// change them, and the update fails.
func (r *applicationCredentialResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	r.checkLinksInPlan(ctx, req, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || req.State.Raw.IsNull() {
		return
	}
	// Only these attributes: types is a plain list and cannot hold an unknown planned value.
	same := true
	for _, name := range []string{"application", "environment", "target"} {
		var planned, current types.String
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(name), &planned)...)
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(name), &current)...)
		if resp.Diagnostics.HasError() {
			return
		}
		same = same && planned.Equal(current)
		if changedKnown(planned, current) {
			warnChangeRefused(&resp.Diagnostics, name, "an application credential", "")
		} else if planned.IsUnknown() && !current.IsNull() && name != "target" {
			warnParentMayChange(&resp.Diagnostics, name, "the credential", name)
		}
	}
	if same {
		// Only application_deployment can change in place, and it is not sent: the rest stays.
		for _, name := range []string{"username", "password", "description", "clusters", "auth_provider"} {
			var v types.String
			resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(name), &v)...)
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(name), v)...)
		}
		var list types.List
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("types"), &list)...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("types"), list)...)
	}
}
