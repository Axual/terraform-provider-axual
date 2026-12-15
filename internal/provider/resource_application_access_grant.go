package provider

import (
	webclient "axual-webclient"
	"context"
	"fmt"
	"time"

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

var _ resource.Resource = &applicationAccessGrantResource{}
var _ resource.ResourceWithImportState = &applicationAccessGrantResource{}
var _ resource.ResourceWithModifyPlan = &applicationAccessGrantResource{}

func NewApplicationAccessGrantResource(provider AxualProvider) resource.Resource {
	return &applicationAccessGrantResource{
		provider: provider,
	}
}

type applicationAccessGrantResource struct {
	provider AxualProvider
}
type applicationAccessGrantData struct {
	Id            types.String `tfsdk:"id"`
	ApplicationId types.String `tfsdk:"application"`
	TopicId       types.String `tfsdk:"topic"`
	EnvironmentId types.String `tfsdk:"environment"`
	Status        types.String `tfsdk:"status"`
	AccessType    types.String `tfsdk:"access_type"`
	RequestAgain  types.String `tfsdk:"request_again"`
	decisionFields
	TopicConfig           types.String `tfsdk:"topic_config"`
	ApplicationPrincipal  types.String `tfsdk:"application_principal"`
	ApplicationCredential types.String `tfsdk:"application_credential"`
}

func (r *applicationAccessGrantResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_access_grant"
}

func (r *applicationAccessGrantResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Application Access Grant resource. Purpose of a grant is to request access to a topic in an environment. Read more: https://docs.axual.io/axual/2026.1/self-service/application-management.html#requesting-topic-access",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Application Access Grant Unique Identifier",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "Status of Application Access Grant",
				Computed:            true,
			},
			"application": schema.StringAttribute{
				MarkdownDescription: "Application Unique Identifier",
				Required:            true,
			},
			"topic": schema.StringAttribute{
				MarkdownDescription: "Topic Unique Identifier",
				Required:            true,
			},
			"environment": schema.StringAttribute{
				MarkdownDescription: "Environment Unique Identifier",
				Required:            true,
			},
			"access_type": schema.StringAttribute{
				MarkdownDescription: "Application Access Type. Accepted values: CONSUMER, PRODUCER",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("CONSUMER", "PRODUCER"),
				},
			},
			"request_again": schema.StringAttribute{
				MarkdownDescription: "Free text. Changing the value asks for access again, once, when the grant is " +
					"`Rejected`, `Revoked` or `Cancelled`: the same grant reopens. On a `Pending` or `Approved` grant a " +
					"change does nothing. It never revokes. A good value is the reason or ticket, for example " +
					"`\"INC-1300: consumer group fixed\"`.",
				Optional: true,
			},
			"decision_reason": decisionReasonAttribute(),
			"decided_at":      decidedAtAttribute(),
			"decided_by":      decidedByAttribute(),
			"topic_config": linkAttribute("The `axual_topic_config.<name>.id` of this topic and environment. " +
				"Terraform then creates the grant after the topic config, and removes it before the topic config. Must be the config of the same topic and environment."),
			"application_principal": linkAttribute("The `axual_application_principal.<name>.id` of this application and environment. " +
				"Terraform then creates the grant after the principal, and removes it before the principal. A change, for example a new principal, is an in-place update."),
			"application_credential": linkAttribute("The `axual_application_credential.<name>.id` of this application and environment. " +
				"Like `application_principal`, for an application that uses a credential (SASL)."),
		},
	}
}

// checkLinks checks the link attributes that are new or changed.
func (r *applicationAccessGrantResource) checkLinks(plan, state applicationAccessGrantData, diags *diag.Diagnostics) {
	app, topic, env := plan.ApplicationId.ValueString(), plan.TopicId.ValueString(), plan.EnvironmentId.ValueString()
	if id, ok := linkToCheck(plan.TopicConfig, state.TopicConfig); ok {
		checkTopicConfigLink(r.provider, path.Root("topic_config"), id, topic, env, diags)
	}
	if id, ok := linkToCheck(plan.ApplicationPrincipal, state.ApplicationPrincipal); ok {
		checkPrincipalLink(r.provider, path.Root("application_principal"), id, app, env, diags)
	}
	if id, ok := linkToCheck(plan.ApplicationCredential, state.ApplicationCredential); ok {
		checkCredentialLink(r.provider, path.Root("application_credential"), id, app, env, diags)
	}
}

func (r *applicationAccessGrantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data applicationAccessGrantData

	diags := req.Config.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}
	r.checkLinks(data, applicationAccessGrantData{}, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	applicationAccessGrantRequestData := webclient.ApplicationAccessGrantRequest{
		EnvironmentId: data.EnvironmentId.ValueString(),
		StreamId:      data.TopicId.ValueString(),
		ApplicationId: data.ApplicationId.ValueString(),
		AccessType:    data.AccessType.ValueString(),
	}

	ApplicationAccessGrant, err := r.provider.client.CreateApplicationAccessGrant(applicationAccessGrantRequestData)
	if err != nil {
		resp.Diagnostics.AddError("Error creating Application Access Grant", withOrderingHint(fmt.Sprintf("Error message: %s", err.Error())))
		return
	}

	data.Id = types.StringValue(ApplicationAccessGrant.Uid)
	data.Status = types.StringValue(ApplicationAccessGrant.Status)
	data.TopicId = types.StringValue(data.TopicId.ValueString())
	data.EnvironmentId = types.StringValue(ApplicationAccessGrant.Environment.Id)
	data.ApplicationId = types.StringValue(data.ApplicationId.ValueString())
	data.decisionFields = decisionFields{}.null()
	if g, err := r.provider.client.GetGrantView(ApplicationAccessGrant.Uid); err == nil {
		data.Status = types.StringValue(g.Status)
		data.decisionFields = decisionFieldsOf(*g)
	}

	tflog.Info(ctx, "Saving Application Access Grant resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *applicationAccessGrantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data applicationAccessGrantData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Info(ctx, fmt.Sprintf("Reading Application Access Grant. Id: %s", data.Id.ValueString()))
	applicationAccessGrant, err := r.provider.client.GetGrantView(data.Id.ValueString())
	if err != nil {
		if isGone(err) {
			tflog.Warn(ctx, fmt.Sprintf("Application Access Grant not found. Id: %s", data.Id.ValueString()))
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Failed to read Application Access Grant",
			fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	tflog.Info(ctx, "mapping the resource")
	data.Id = types.StringValue(applicationAccessGrant.Uid)
	data.Status = types.StringValue(applicationAccessGrant.Status)
	data.ApplicationId = types.StringValue(applicationAccessGrant.ApplicationUid)
	data.TopicId = types.StringValue(applicationAccessGrant.TopicUid)
	data.EnvironmentId = types.StringValue(applicationAccessGrant.EnvironmentUid)
	// GrantView upper-cases the access type ("Producer" from the API, "PRODUCER" in config).
	data.AccessType = types.StringValue(applicationAccessGrant.AccessType)
	data.decisionFields = decisionFieldsOf(*applicationAccessGrant)

	tflog.Info(ctx, "Saving Application Access Grant resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *applicationAccessGrantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state applicationAccessGrantData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.ApplicationId.Equal(state.ApplicationId) || !plan.TopicId.Equal(state.TopicId) ||
		!plan.EnvironmentId.Equal(state.EnvironmentId) || !plan.AccessType.Equal(state.AccessType) {
		resp.Diagnostics.AddError(
			"Application Access Grant cannot be updated",
			`The Axual API does not support changing the application, topic, environment or access_type of a grant.
Add a new axual_application_access_grant block for the new access, and remove this one when it is no longer needed
(removing an Approved grant revokes it).

For detailed instructions, see: https://registry.terraform.io/providers/Axual/axual/latest/docs/guides/manage-application-access-to-topics`)
		return
	}

	// Only request_again and the link attributes can change in place. A link is not sent.
	r.checkLinks(plan, state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	g, err := r.provider.client.GetGrantView(state.Id.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read Application Access Grant", err.Error())
		return
	}
	if !plan.RequestAgain.Equal(state.RequestAgain) && !plan.RequestAgain.IsNull() && g.IsClosed() {
		tflog.Info(ctx, fmt.Sprintf("Requesting grant %s again (was %s)", g.Uid, g.Status))
		if _, err := r.provider.client.CreateApplicationAccessGrant(webclient.ApplicationAccessGrantRequest{
			EnvironmentId: state.EnvironmentId.ValueString(),
			StreamId:      state.TopicId.ValueString(),
			ApplicationId: state.ApplicationId.ValueString(),
			AccessType:    state.AccessType.ValueString(),
		}); err != nil {
			resp.Diagnostics.AddError("Failed to request access again", err.Error())
			return
		}
		if g, err = r.provider.client.GetGrantView(state.Id.ValueString()); err != nil {
			resp.Diagnostics.AddError("Failed to read Application Access Grant", err.Error())
			return
		}
	}
	plan.Id = state.Id
	if plan.Status.IsUnknown() {
		plan.Status = types.StringValue(g.Status)
		plan.decisionFields = decisionFieldsOf(*g)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// ModifyPlan explains a closed grant, and plans the result of a changed request_again.
func (r *applicationAccessGrantResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, state applicationAccessGrantData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if ownersKnown(plan.ApplicationId, plan.TopicId, plan.EnvironmentId) {
		r.checkLinks(plan, state, &resp.Diagnostics)
	}
	if resp.Diagnostics.HasError() || req.State.Raw.IsNull() {
		return
	}
	// Fail in the plan, not only at apply: the API can't move a grant to another application, topic,
	// environment or access type.
	for _, c := range []struct {
		name        string
		plan, state types.String
	}{{"application", plan.ApplicationId, state.ApplicationId}, {"topic", plan.TopicId, state.TopicId},
		{"environment", plan.EnvironmentId, state.EnvironmentId}, {"access_type", plan.AccessType, state.AccessType}} {
		if !c.plan.IsUnknown() && !c.plan.Equal(c.state) {
			resp.Diagnostics.AddAttributeError(path.Root(c.name), "Application Access Grant cannot be updated",
				fmt.Sprintf("%s can't change on an existing grant. Add a new axual_application_access_grant block for the new access, "+
					"and remove this one when it is no longer needed (removing an Approved grant revokes it).", c.name))
		}
	}
	if resp.Diagnostics.HasError() || plan.ApplicationId.IsUnknown() {
		return
	}
	status := state.Status.ValueString()
	changed := !plan.RequestAgain.Equal(state.RequestAgain) && !plan.RequestAgain.IsNull()
	closed := status == "Rejected" || status == "Revoked" || status == "Cancelled"
	if !changed && !closed {
		// Only a link changed: nothing is sent, so the status stays.
		plan.Status = state.Status
		plan.decisionFields = state.decisionFields
		resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
		return
	}
	name := grantName(webclient.GrantView{ApplicationUid: state.ApplicationId.ValueString(), AccessType: state.AccessType.ValueString(),
		TopicUid: state.TopicId.ValueString(), EnvironmentUid: state.EnvironmentId.ValueString()})
	g, err := r.provider.client.GetGrantView(state.Id.ValueString())
	if err == nil {
		name = grantName(*g)
	}

	switch {
	case changed && closed:
		// Pending in a Stream owner environment, Approved in an Auto environment.
		plan.Status = types.StringUnknown()
		plan.decisionFields = decisionFields{}.unknown()
		resp.Diagnostics.AddWarning(fmt.Sprintf("Grant %s will be requested again", name),
			fmt.Sprintf("The grant is %s and request_again changed, so the apply asks for access again.", status))
	case changed:
		plan.Status = state.Status
		plan.decisionFields = state.decisionFields
		resp.Diagnostics.AddWarning(fmt.Sprintf("Grant %s is %s, nothing to request", name, status),
			"request_again changed, but only a Rejected, Revoked or Cancelled grant can be requested again. Nothing is sent; the new value is stored. "+
				"After a reject or revoke, change request_again once more to ask again.")
	case closed:
		detail := "Change request_again in a PR to ask again, or request again in the UI."
		summary := fmt.Sprintf("Grant %s is %s", name, status)
		reason := state.DecisionReason.ValueString()
		switch {
		case status == "Cancelled" || (err == nil && closedByRequester(*g)):
			// The application team's own close, or a cancel: there is no reason from the topic team.
			if err == nil && g.ProcessedBy != "" {
				summary = fmt.Sprintf("Grant %s is %s by %s", name, status, g.ProcessedBy)
			}
			reason = ""
		case err == nil && g.ProcessedBy != "":
			// Closed by someone else than the requester: usually the topic team, but it can also be another
			// member of the application team or an admin. Under decision = "DENIED" in the topic repository a
			// new request is rejected again by its next apply, so asking again only helps after they agree.
			summary = fmt.Sprintf("Grant %s is %s by %s", name, status, g.ProcessedBy)
			detail = "Closed by another user than the one who requested it. If the topic team set decision = \"DENIED\", ask them first: " +
				"a new request is rejected again. Otherwise change request_again in a PR, or request again in the UI."
		}
		if reason != "" {
			detail = fmt.Sprintf("Reason from the topic team: %q.\n%s", reason, detail)
		}
		resp.Diagnostics.AddWarning(summary, detail)
		return
	default:
		return
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func (r *applicationAccessGrantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data applicationAccessGrantData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	applicationAccessGrant, err := r.provider.client.GetApplicationAccessGrant(data.Id.ValueString())
	if err != nil {
		// If grant not found, it's already deleted - success
		if isGone(err) {
			tflog.Info(ctx, fmt.Sprintf("Grant already deleted. Id: %s", data.Id.ValueString()))
			return
		}
		resp.Diagnostics.AddError("Failed to get Application Access Grant", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	// Terminal states - grant is already "destroyed", just remove from state
	// We check this BEFORE attempting any API calls to avoid "invalid state" errors
	// This also handles the case where approval resource revoked the grant at the same time.
	if isGrantClosed(applicationAccessGrant.Status) {
		tflog.Info(ctx, fmt.Sprintf("Grant is in terminal state (%s), removing from state. Id: %s",
			applicationAccessGrant.Status, data.Id.ValueString()))
		return
	}

	// Pending grants - can be cancelled
	if applicationAccessGrant.Links.Cancel.Href != "" {
		tflog.Info(ctx, fmt.Sprintf("Cancelling pending grant. Id: %s", data.Id.ValueString()))
		// Retry logic for cancelling the grant to give time for Kafka to propagate changes
		err1 := Retry(3, 3*time.Second, func() error {
			return r.provider.client.CancelGrant(data.Id.ValueString())
		})
		if err1 != nil {
			resp.Diagnostics.AddError("Unable to cancel Application Access Grant", fmt.Sprintf("Error message after retries: %s", err1))
			return
		}
		return
	}

	// Approved grants - revoke first, then remove from state
	// This enables terraform destroy to work after import, when the dependency
	// between grant and approval resources is lost and they're destroyed in parallel
	if applicationAccessGrant.Status == "Approved" && applicationAccessGrant.Links.Revoke.Href != "" {
		tflog.Info(ctx, fmt.Sprintf("Revoking approved grant before deletion. Id: %s", data.Id.ValueString()))
		err := r.provider.client.RevokeOrDenyGrant(data.Id.ValueString(), "Revoked during terraform destroy")
		if err != nil {
			// Handle race condition: approval resource may have been revoked at the same time
			// The API is not idempotent - revoking an already-revoked grant throws an error
			// Re-fetch grant to check if it's now in a terminal state
			tflog.Warn(ctx, fmt.Sprintf("Revoke failed, checking if grant was revoked by another process. Id: %s, Error: %s",
				data.Id.ValueString(), err.Error()))

			updatedGrant, fetchErr := r.provider.client.GetApplicationAccessGrant(data.Id.ValueString())
			if fetchErr != nil {
				if isGone(fetchErr) {
					tflog.Info(ctx, fmt.Sprintf("Grant was deleted by another process. Id: %s", data.Id.ValueString()))
					return
				}
				resp.Diagnostics.AddError("Failed to revoke grant during deletion",
					fmt.Sprintf("Original error: %s", err.Error()))
				return
			}

			// If grant is now in terminal state, someone else handled it - success
			if isGrantClosed(updatedGrant.Status) {
				tflog.Info(ctx, fmt.Sprintf("Grant was revoked by another process (status: %s). Id: %s",
					updatedGrant.Status, data.Id.ValueString()))
				return
			}

			// Still not terminal - report the original error
			resp.Diagnostics.AddError("Failed to revoke grant during deletion",
				fmt.Sprintf("Error message: %s", err.Error()))
			return
		}
		tflog.Info(ctx, fmt.Sprintf("Grant revoked successfully, removing from state. Id: %s", data.Id.ValueString()))
		return
	}

	// Unexpected state - shouldn't reach here
	resp.Diagnostics.AddError(
		"Application Access Grant cannot be deleted",
		fmt.Sprintf("Grant is in unexpected state: %s", applicationAccessGrant.Status))
}

func (r *applicationAccessGrantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
