package provider

import (
	webclient "axual-webclient"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &applicationPrincipalResource{}
var _ resource.ResourceWithImportState = &applicationPrincipalResource{}
var _ resource.ResourceWithModifyPlan = &applicationPrincipalResource{}

func NewApplicationPrincipalResource(provider AxualProvider) resource.Resource {
	return &applicationPrincipalResource{
		provider: provider,
	}
}

type applicationPrincipalResource struct {
	provider AxualProvider
}

type applicationPrincipalResourceData struct {
	Principal   types.String `tfsdk:"principal"`
	PrivateKey  types.String `tfsdk:"private_key"`
	Application types.String `tfsdk:"application"`
	Environment types.String `tfsdk:"environment"`
	Custom      types.Bool   `tfsdk:"custom"`
	Active      types.Bool   `tfsdk:"active"`
	Id          types.String `tfsdk:"id"`
	// ApplicationDeployment only orders resources (a link); it is not sent.
	ApplicationDeployment types.String `tfsdk:"application_deployment"`
}

func (r *applicationPrincipalResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_principal"
	// A new certificate rotates the principal to a new one with a new ID, inside Update.
	resp.ResourceBehavior.MutableIdentity = true
}

// trimSpaceSemanticallyEqual suppresses diffs caused only by surrounding whitespace.
// This is needed because the Create function trims whitespace before sending to the API,
// so the API returns a trimmed value, while the Terraform config (from file()) may include
// a trailing newline. Without this, every import would show a spurious replacement diff.
type trimSpaceSemanticallyEqual struct{}

func (m trimSpaceSemanticallyEqual) Description(_ context.Context) string {
	return "Suppresses diffs caused only by surrounding whitespace differences."
}

func (m trimSpaceSemanticallyEqual) MarkdownDescription(_ context.Context) string {
	return "Suppresses diffs caused only by surrounding whitespace differences."
}

func (m trimSpaceSemanticallyEqual) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.StateValue.IsNull() || req.StateValue.IsUnknown() || req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if strings.TrimSpace(req.StateValue.ValueString()) == strings.TrimSpace(req.ConfigValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// adoptsPrivateKey reports a private_key set in config against a null state. The API never returns
// the key, so this is an imported principal, not a rotation.
func adoptsPrivateKey(state, plan types.String) bool {
	return state.IsNull() && !plan.IsNull() && !plan.IsUnknown()
}

// isCertificateChanging returns true when principal or private_key differs between plan and state,
// or is only known at apply. The id plan modifier uses it to mark id as (known after apply).
func isCertificateChanging(ctx context.Context, plan tfsdk.Plan, state tfsdk.State) bool {
	if state.Raw.IsNull() {
		return false // Create operation — not an update
	}
	var planPrincipal, statePrincipal, planPrivateKey, statePrivateKey types.String
	plan.GetAttribute(ctx, path.Root("principal"), &planPrincipal)
	state.GetAttribute(ctx, path.Root("principal"), &statePrincipal)
	plan.GetAttribute(ctx, path.Root("private_key"), &planPrivateKey)
	state.GetAttribute(ctx, path.Root("private_key"), &statePrivateKey)
	if planPrincipal.IsUnknown() || planPrivateKey.IsUnknown() {
		return true
	}
	if !planPrincipal.IsNull() && !statePrincipal.IsNull() && !statePrincipal.IsUnknown() &&
		strings.TrimSpace(planPrincipal.ValueString()) != strings.TrimSpace(statePrincipal.ValueString()) {
		return true
	}
	if adoptsPrivateKey(statePrivateKey, planPrivateKey) {
		return false
	}
	// Compare like principal: ignore leading/trailing whitespace so a trailing newline in a key
	// file does not show as a phantom rotation in the plan (apply trims too, so nothing changes).
	return strings.TrimSpace(planPrivateKey.ValueString()) != strings.TrimSpace(statePrivateKey.ValueString())
}

// unknownWhenCertChangesString marks a string attribute as (known after apply)
// during certificate rotation so Terraform's plan matches what Update actually produces.
type unknownWhenCertChangesString struct{}

func (m unknownWhenCertChangesString) Description(_ context.Context) string {
	return "Marks attribute as unknown when the certificate is being rotated."
}
func (m unknownWhenCertChangesString) MarkdownDescription(_ context.Context) string {
	return "Marks attribute as unknown when the certificate is being rotated."
}
func (m unknownWhenCertChangesString) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if isCertificateChanging(ctx, req.Plan, req.State) {
		resp.PlanValue = types.StringUnknown()
	}
}

func (r *applicationPrincipalResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "An Application Principal is a security principal (certificate or comparable) that uniquely authenticates an Application in an Environment. Read more: https://docs.axual.io/axual/2026.1/self-service/application-management.html#configuring-application-securityauthentication",

		Attributes: map[string]schema.Attribute{
			"principal": schema.StringAttribute{
				MarkdownDescription: "The principal of an Application for an Environment: the PEM certificate (chain), or the client ID when `custom = true`. Platform Manager checks that a certificate is not expired and, when the instance has CA certificates, that it chains to one of them.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					trimSpaceSemanticallyEqual{},
				},
			},
			"private_key": schema.StringAttribute{
				MarkdownDescription: "The private key of the certificate in `principal`. Required for a Connector or KSML application; Platform Manager refuses it for a Custom application. Must be an unencrypted RSA key in PKCS#8 PEM format (`-----BEGIN PRIVATE KEY-----`). If committing terraform configuration(.tf) file in version control repository, please make sure there is a secure way of providing private key for a Connector application's Application Principal. Here are best practices for handling secrets in Terraform: https://blog.gitguardian.com/how-to-handle-secrets-in-terraform/.",
				Optional:            true,
				Sensitive:           true,
				PlanModifiers: []planmodifier.String{
					// Same as principal: suppress whitespace-only diffs (e.g. a trailing newline from
					// file()) so they don't surface as a misleading rotation in the plan.
					trimSpaceSemanticallyEqual{},
				},
			},
			"application": schema.StringAttribute{
				MarkdownDescription: "A valid UID of an existing application",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"environment": schema.StringAttribute{
				MarkdownDescription: "A valid Uid of an existing environment",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"active": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Activation intent for Connector application principals. On **create**, the principal is activated when `active=true`. On **certificate rotation**, the rotated principal is activated when either you turn `active` on in this apply (a transition from unset/`false` to `true`) OR the principal being replaced is currently active in the live API (activation is inherited). A stale `active=true` that was already in state (no transition) does **not** force activation on rotation — it defers to live API status; toggle off/on to force it. Omitting the attribute leaves it unset (inactive intent). This attribute is **not** refreshed from the API on Read — it reflects the last value set by Terraform, not live API state. An active principal can only be deleted while the connector is undeployed; see \"Deleting an active principal\".",
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Application Principal ID",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					unknownWhenCertChangesString{},
				},
			},
			"custom": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "A boolean identifying whether we are creating a custom principal. If true, the custom principal will be stored in `principal` property. Custom principal allows an application with SASL+OAUTHBEARER to produce/consume a topic. Custom Application Principal certificate is used to authenticate your application with an IAM provider using the custom ApplicationPrincipal as Client ID",
			},
			"application_deployment": linkAttribute("The `axual_application_deployment.<name>.id` of this application and environment. " +
				"Terraform then creates the principal after the deployment. Needed only when Platform Manager wants the deployment first; " +
				"don't set it when that deployment has `access_grants` with a grant that links this principal: that is a cycle."),
		},
	}
}

func (r *applicationPrincipalResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data applicationPrincipalResourceData

	diags := req.Config.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}
	r.checkLinks(data, applicationPrincipalResourceData{}, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	applicationPrincipalRequest, err := createApplicationPrincipalRequestFromData(ctx, &data, r)
	if err != nil {
		resp.Diagnostics.AddError("Error creating CREATE request struct for application principal resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	tflog.Info(ctx, "Create application principal request", map[string]interface{}{
		"application": applicationPrincipalRequest[0].Application,
		"environment": applicationPrincipalRequest[0].Environment,
		"custom":      applicationPrincipalRequest[0].Custom,
	})
	applicationPrincipal, err := r.provider.client.CreateApplicationPrincipal(applicationPrincipalRequest)
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for application principal resource", fmt.Sprintf("Error message: %s %s", applicationPrincipal, err))
		return
	}

	var trimmedResponse = strings.Trim(string(applicationPrincipal), "\"")
	returnedUid := strings.ReplaceAll(trimmedResponse, fmt.Sprintf("%s/%s", r.provider.client.ApiURL, "application_principals/"), "")

	data.Id = types.StringValue(returnedUid)
	// Save now: when a later step fails, Terraform still knows the principal and replaces it on the next apply.
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	application, err := r.provider.client.GetApplication(data.Application.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read application to determine type, got error: %s", err))
		return
	}
	warnActiveOnNonConnector(&resp.Diagnostics, application, data.Active)

	// Only Connectors support activation. For non-Connectors, leave data.Active exactly as the user
	// wrote it — never overwrite with false, or active=true config would mismatch active=false state
	// and produce a perma-diff on every plan (warnActiveOnNonConnector already flags the no-op).
	if application.ApplicationType == "Connector" {
		if boolTrue(data.Active) {
			err = r.provider.client.ActivateApplicationPrincipal(returnedUid)
			if err != nil {
				resp.Diagnostics.AddError("Client Error", withOrderingHint(fmt.Sprintf("Unable to activate application principal, got error: %s", err)))
				return
			}
			data.Active = types.BoolValue(true)
		} else if !data.Active.IsNull() {
			data.Active = types.BoolValue(false)
		}
	}

	tflog.Trace(ctx, "Created an application principal resource")
	tflog.Info(ctx, "Saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *applicationPrincipalResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data applicationPrincipalResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	applicationPrincipal, err := r.provider.client.ReadApplicationPrincipal(data.Id.ValueString())
	if err != nil {
		if errors.Is(err, webclient.NotFoundError) {
			tflog.Error(ctx, fmt.Sprintf("Application Principal not found. Id: %s", data.Id.ValueString()))
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read application principal, got error: %s", err))
		}
		return
	}

	tflog.Info(ctx, "mapping the resource")
	mapApplicationPrincipalResponseToData(ctx, &data, applicationPrincipal)

	tflog.Info(ctx, "saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *applicationPrincipalResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state, plan applicationPrincipalResourceData
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	r.checkLinks(plan, state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if onlyPrincipalLinkChanged(plan, state) {
		plan.Id = state.Id
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}

	oldId := state.Id.ValueString()
	application, err := r.provider.client.GetApplication(plan.Application.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read application to determine type, got error: %s", err))
		return
	}
	warnActiveOnNonConnector(&resp.Diagnostics, application, plan.Active)

	// Cert-unchanged fast path: only `active` (or other non-cert attrs) changed.
	// Skip rotation — POST with the same fingerprint returns errmsg.duplicate.principal.
	// No deactivate API exists; active=false is a write-only intent (atomic swap by activating another principal).
	privateKeyUnchanged := strings.TrimSpace(plan.PrivateKey.ValueString()) == strings.TrimSpace(state.PrivateKey.ValueString()) ||
		adoptsPrivateKey(state.PrivateKey, plan.PrivateKey)
	certUnchanged := strings.TrimSpace(plan.Principal.ValueString()) == strings.TrimSpace(state.Principal.ValueString()) &&
		privateKeyUnchanged
	if certUnchanged {
		tflog.Info(ctx, fmt.Sprintf("Update application principal: cert unchanged for %s, no rotation", oldId))
		active, err := r.resolveActivation(ctx, oldId, plan, application)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", err.Error())
			return
		}
		plan.Active = active
		plan.Id = state.Id
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}

	// Cert rotation: create new principal, activate (if Connector), delete old.
	principalReq, err := createApplicationPrincipalRequestFromData(ctx, &plan, r)
	if err != nil {
		resp.Diagnostics.AddError("Error creating UPDATE request struct for application principal resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	tflog.Info(ctx, fmt.Sprintf("Update application principal: creating new principal to replace %s", oldId))
	newPrincipal, err := r.provider.client.CreateApplicationPrincipal(principalReq)
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error during application principal update", fmt.Sprintf("Error message: %s %s", newPrincipal, err))
		return
	}
	trimmedResponse := strings.Trim(string(newPrincipal), "\"")
	newId := strings.ReplaceAll(trimmedResponse, fmt.Sprintf("%s/%s", r.provider.client.ApiURL, "application_principals/"), "")

	// Save newId to state immediately, before activation and deletion of the old principal.
	// The new principal already exists in the API; if a later step fails we must still track it,
	// otherwise it becomes an orphan (in the API but not in state) — Terraform can no longer manage
	// it, and retrying the same cert hits errmsg.duplicate.principal forever.
	plan.Id = types.StringValue(newId)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.activateRotatedPrincipal(ctx, oldId, newId, plan, state, application); err != nil {
		// Activation failed, so the new principal is useless (inactive) while the old one is still
		// active (activation is what deactivates the old). Roll back: delete newId and restore state to
		// the old principal. The retry then re-runs a clean full rotation — and because the failed newId
		// is gone, its fingerprint is free, so CREATE no longer hits errmsg.duplicate.principal.
		// This works regardless of whether activation was an explicit active=true or an inherited one,
		// because we recover by restarting the rotation rather than persisting the (unrepresentable)
		// inherited intent.
		if delErr := r.provider.client.DeleteApplicationPrincipal(newId); delErr != nil {
			// Double failure: activation AND rollback both failed. Keep newId in state (the early save
			// above) — reverting to oldId would orphan newId and, worse, make the next apply rotate the
			// same cert into errmsg.duplicate.principal forever. With newId tracked, a retry takes the
			// cert-unchanged fast path instead. Both principals now exist; the user must clean up.
			resp.Diagnostics.AddError(
				"Client Error",
				fmt.Sprintf("New principal %s was created but activation failed (%s), and rolling it back also failed (%s). "+
					"Old principal %s is still active. Manually delete %s, then re-run apply; or activate %s manually.",
					newId, err, delErr, oldId, newId, newId),
			)
			return
		}
		// Rollback succeeded — restore state to the pre-update old principal so the retry rotates afresh.
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		resp.Diagnostics.AddError(
			"Client Error",
			fmt.Sprintf("Activation of new principal failed: %s. Rolled back (deleted %s); old principal %s is unchanged and still active. "+
				"Re-run apply to retry the rotation.", err, newId, oldId),
		)
		return
	}

	tflog.Info(ctx, fmt.Sprintf("Deleting old application principal %s", oldId))
	if err := r.provider.client.DeleteApplicationPrincipal(oldId); err != nil {
		// newId is already in state, so this is not an orphan. Error (mirroring the activation-failure
		// path) so the failure is loud; the user deletes the old principal manually, then a re-run
		// sees no diff. State holding newId means this cannot accumulate orphans.
		resp.Diagnostics.AddError(
			"Client Error",
			fmt.Sprintf("New principal %s is active, but old principal %s could not be deleted: %s. Delete it manually.", newId, oldId, err),
		)
		return
	}

	// State was already saved with newId right after the new principal was created (see above);
	// plan has not changed since, so no second resp.State.Set is needed here.
	tflog.Trace(ctx, "Updated application principal resource")
}

func (r *applicationPrincipalResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data applicationPrincipalResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	err := ignoreGone(r.provider.client.DeleteApplicationPrincipal(data.Id.ValueString()))
	if err != nil {
		resp.Diagnostics.AddError("Client Error", withOrderingHint(fmt.Sprintf("Unable to delete application principal, got error: %s", err)))
		return
	}
}

// ModifyPlan checks a new or changed link in the plan when the application and environment are known.
func (r *applicationPrincipalResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, state applicationPrincipalResourceData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if !resp.Diagnostics.HasError() && ownersKnown(plan.Application, plan.Environment) {
		r.checkLinks(plan, state, &resp.Diagnostics)
	}
}

func (r *applicationPrincipalResource) checkLinks(plan, state applicationPrincipalResourceData, diags *diag.Diagnostics) {
	if id, ok := linkToCheck(plan.ApplicationDeployment, state.ApplicationDeployment); ok {
		checkDeploymentLink(r.provider, path.Root("application_deployment"), id, plan.Application.ValueString(), plan.Environment.ValueString(), diags)
	}
}

// onlyPrincipalLinkChanged: only application_deployment differs, so the update sends nothing.
func onlyPrincipalLinkChanged(plan, state applicationPrincipalResourceData) bool {
	return plan.Principal.Equal(state.Principal) && plan.PrivateKey.Equal(state.PrivateKey) &&
		plan.Application.Equal(state.Application) && plan.Environment.Equal(state.Environment) &&
		plan.Custom.Equal(state.Custom) && plan.Active.Equal(state.Active)
}

func (r *applicationPrincipalResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// boolTrue reports whether v is known and true.
func boolTrue(v types.Bool) bool {
	return !v.IsNull() && !v.IsUnknown() && v.ValueBool()
}

// warnActiveOnNonConnector emits a non-blocking warning when active=true was set on a
// non-Connector application. Activation is only supported for Connector applications, so the
// attribute silently has no effect otherwise; the warning makes that explicit to the user.
func warnActiveOnNonConnector(diags *diag.Diagnostics, app *webclient.ApplicationResponse, active types.Bool) {
	if app.ApplicationType != "Connector" && boolTrue(active) {
		diags.AddWarning(
			"active attribute has no effect",
			fmt.Sprintf(
				"active=true was set but application type is %q. "+
					"Principal activation is only supported for Connector applications.",
				app.ApplicationType,
			),
		)
	}
}

// resolveActivation activates the principal at `id` when the user explicitly opted in
// (active=true) and the application is a Connector. Used by the cert-unchanged update path
// (in-place activation toggle): a principal is activated iff active=true is set in config.
//
// `active` mirrors config (the attribute is Optional, not Computed), so the returned value is
// always plan.Active — null stays null (non-Connector and omitted intent never gain a value).
func (r *applicationPrincipalResource) resolveActivation(ctx context.Context, id string, plan applicationPrincipalResourceData, app *webclient.ApplicationResponse) (types.Bool, error) {
	if app.ApplicationType == "Connector" && boolTrue(plan.Active) {
		// Activating a principal that already is active fails in Platform Manager (a 403 with an
		// optimistic locking error). This is the normal case after `terraform import`, whose state
		// has no `active` value, so a principal that is already active is left as it is.
		if current, err := r.provider.client.ReadApplicationPrincipal(id); err == nil && current.Active != nil && *current.Active {
			tflog.Info(ctx, fmt.Sprintf("Application principal %s is already active", id))
			return plan.Active, nil
		}
		tflog.Info(ctx, fmt.Sprintf("Activating application principal %s", id))
		if err := r.provider.client.ActivateApplicationPrincipal(id); err != nil {
			return types.BoolNull(), fmt.Errorf("unable to activate application principal: %w", err)
		}
	} else {
		tflog.Info(ctx, fmt.Sprintf("Skipping activation of application principal %s (active not explicitly true or non-Connector)", id))
	}
	return plan.Active, nil
}

// activateRotatedPrincipal decides activation for the cert-rotation update path. It activates the
// newly created principal (newId) when EITHER:
//
//	(1) the user explicitly turned activation on this apply — a config transition active false/null
//	    -> true (boolTrue(plan.Active) && !boolTrue(state.Active)); state.Active is the last value
//	    Terraform wrote, so this is a reliable config-transition test (not a question about API
//	    truth), OR
//	(2) the principal being replaced (oldId) is currently active in the LIVE API — inherit
//	    activation across the rotation.
//
// A persistent active=true that was already in state (no transition) does NOT force activation: it
// defers to the old principal's live API status, so a stale active=true cannot wrongly reactivate
// after an atomic swap or an external (UI / another .tf) deactivation.
func (r *applicationPrincipalResource) activateRotatedPrincipal(ctx context.Context, oldId, newId string, plan, state applicationPrincipalResourceData, app *webclient.ApplicationResponse) error {
	if app.ApplicationType != "Connector" {
		return nil
	}

	shouldActivate := false
	if boolTrue(plan.Active) && !boolTrue(state.Active) {
		// (1) Explicit fresh intent — config transition to true this apply.
		shouldActivate = true
	} else {
		// (2) Inherit the old principal's LIVE API status. Read just-before-rotation so external
		// deactivations are seen (state.Active is unreliable as an API-status proxy here).
		oldP, err := r.provider.client.ReadApplicationPrincipal(oldId)
		if err != nil {
			return fmt.Errorf("unable to read old principal status before rotation: %w", err)
		}
		shouldActivate = oldP.Active != nil && *oldP.Active
	}

	if shouldActivate {
		tflog.Info(ctx, fmt.Sprintf("Activating rotated application principal %s", newId))
		if err := r.provider.client.ActivateApplicationPrincipal(newId); err != nil {
			return fmt.Errorf("unable to activate rotated application principal: %w", err)
		}
	} else {
		tflog.Info(ctx, fmt.Sprintf("Not activating rotated application principal %s (no fresh active=true and old principal inactive)", newId))
	}
	return nil
}

func createApplicationPrincipalRequestFromData(ctx context.Context, data *applicationPrincipalResourceData, r *applicationPrincipalResource) ([1]webclient.ApplicationPrincipalRequest, error) {
	rawEnvironment, err := data.Environment.ToTerraformValue(ctx)
	if err != nil {
		return [1]webclient.ApplicationPrincipalRequest{}, err
	}
	var environment string
	err = rawEnvironment.As(&environment)
	if err != nil {
		return [1]webclient.ApplicationPrincipalRequest{}, err
	}
	environment = fmt.Sprintf("%s/%v", r.provider.client.ApiURL, environment)

	rawApplication, err := data.Application.ToTerraformValue(ctx)
	if err != nil {
		return [1]webclient.ApplicationPrincipalRequest{}, err
	}
	var application string
	err = rawApplication.As(&application)
	if err != nil {
		return [1]webclient.ApplicationPrincipalRequest{}, err
	}
	application = fmt.Sprintf("%s/applications/%v", r.provider.client.ApiURL, application)

	var applicationPrincipalRequestArray [1]webclient.ApplicationPrincipalRequest
	applicationPrincipalRequestArray[0] =
		webclient.ApplicationPrincipalRequest{
			Principal:   strings.TrimSpace(data.Principal.ValueString()),
			Application: application,
			Environment: environment,
		}
	// optional fields
	if !data.Custom.IsNull() && data.Custom.ValueBool() {
		applicationPrincipalRequestArray[0].Custom = data.Custom.ValueBool()
	}
	if !data.PrivateKey.IsNull() {
		applicationPrincipalRequestArray[0].PrivateKey = strings.TrimSpace(data.PrivateKey.ValueString())
	}
	return applicationPrincipalRequestArray, err
}

func mapApplicationPrincipalResponseToData(_ context.Context, data *applicationPrincipalResourceData, applicationPrincipal *webclient.ApplicationPrincipalResponse) {
	data.Id = types.StringValue(applicationPrincipal.Uid)
	data.Environment = types.StringValue(applicationPrincipal.Embedded.Environment.Uid)
	data.Application = types.StringValue(applicationPrincipal.Embedded.Application.Uid)
	// active is intentionally not refreshed from the API. It is write-only intent:
	// Terraform sets it on Create/Update; Read() preserving the prior state value prevents
	// false drift when another principal is externally activated (atomic swap by the API
	// silently deactivates this one). Perpetual re-activation loops are avoided this way.
	// Branch on API type: only SSL deals with PEM certificate files.
	if applicationPrincipal.Type == "OAUTH" {
		data.Custom = types.BoolValue(true)
		data.Principal = types.StringValue(applicationPrincipal.Principal)
	} else {
		// SSL: applicationPem contains the full PEM certificate chain.
		// Preserve existing state value when only whitespace differs. The API returns
		// trimmed values, but the config (from file()) may include a trailing newline.
		apiPrincipal := applicationPrincipal.ApplicationPem
		if !data.Principal.IsNull() && !data.Principal.IsUnknown() &&
			strings.TrimSpace(data.Principal.ValueString()) == strings.TrimSpace(apiPrincipal) {
			// Keep existing state value — semantically equal
		} else {
			data.Principal = types.StringValue(apiPrincipal)
		}
	}
}
