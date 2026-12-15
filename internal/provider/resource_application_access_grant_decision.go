package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var (
	_           resource.ResourceWithModifyPlan     = &grantDecisionResource{}
	_           resource.ResourceWithImportState    = &grantDecisionResource{}
	_           resource.ResourceWithIdentity       = &grantDecisionResource{}
	_           resource.ResourceWithValidateConfig = &grantDecisionResource{}
	_           resource.ResourceWithMoveState      = &grantDecisionResource{}
	lookupPaths                                     = []path.Path{path.Root("application"), path.Root("topic"), path.Root("environment"), path.Root("access_type")}
)

func NewApplicationAccessGrantDecisionResource(provider AxualProvider) resource.Resource {
	return &grantDecisionResource{provider: provider}
}

type grantDecisionResource struct {
	provider AxualProvider
}

type grantDecisionData struct {
	Id              types.String `tfsdk:"id"`
	Application     types.String `tfsdk:"application"`
	Topic           types.String `tfsdk:"topic"`
	Environment     types.String `tfsdk:"environment"`
	AccessType      types.String `tfsdk:"access_type"`
	Decision        types.String `tfsdk:"decision"`
	Reason          types.String `tfsdk:"reason"`
	RevokeOnDestroy types.Bool   `tfsdk:"revoke_on_destroy"`
	GrantId         types.String `tfsdk:"grant_id"`
	CurrentStatus   types.String `tfsdk:"current_status"`
	ClosedOutside   types.Bool   `tfsdk:"closed_outside_terraform"`
	ApplicationUid  types.String `tfsdk:"application_uid"`
	TopicConfig     types.String `tfsdk:"topic_config"`
}

type grantDecisionIdentity struct {
	Topic       types.String `tfsdk:"topic"`
	Environment types.String `tfsdk:"environment"`
	AccessType  types.String `tfsdk:"access_type"`
	Application types.String `tfsdk:"application"`
}

// grantDecisionPrivate is kept in private state. Read stores what it saw of the grant, so a plan
// for an existing block depends only on the state (a saved plan is planned again at apply).
type grantDecisionPrivate struct {
	CanApprove bool `json:"can_approve"`
	CanDeny    bool `json:"can_deny"`
	CanRevoke  bool `json:"can_revoke"`
	Known      bool `json:"known"`
	// Reopened and ClosedBy describe the grant's last close, for the warnings.
	Reopened bool   `json:"reopened"`
	ClosedBy string `json:"closed_by,omitempty"`
	// CloseKey and ByRequester describe the grant's last close (closeKey, closedByRequester), so a plan
	// can compute closed_outside_terraform from the state; the apply checks CloseKey before it acts.
	CloseKey    string `json:"close_key,omitempty"`
	ByRequester bool   `json:"by_requester,omitempty"`
	// Removed: the last close is the revoke of a removed decision block (removedByTerraform).
	Removed bool `json:"removed,omitempty"`
	// OwnClose is the closeKey right after this decision's own last reject or revoke.
	OwnClose string `json:"own_close,omitempty"`
	// SeenApp is the application UID of the grant Read found, compared with application_uid.
	SeenApp string `json:"seen_app,omitempty"`
}

const grantDecisionPrivateKey = "grant_decision"

type privateGetter interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}

type privateSetter interface {
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

func readDecisionPrivate(ctx context.Context, p privateGetter) grantDecisionPrivate {
	var out grantDecisionPrivate
	if b, _ := p.GetKey(ctx, grantDecisionPrivateKey); len(b) > 0 {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// observed is what the provider stores about a grant (nil: none found), with the key of its own last
// close.
func observed(g *webclient.GrantView, ownClose string) grantDecisionPrivate {
	if g == nil {
		return grantDecisionPrivate{Known: true, OwnClose: ownClose}
	}
	return grantDecisionPrivate{CanApprove: g.CanApprove, CanDeny: g.CanDeny, CanRevoke: g.CanRevoke, Known: true,
		Reopened: reopened(*g), ClosedBy: g.ProcessedBy, CloseKey: closeKey(*g), ByRequester: closedByRequester(*g), OwnClose: ownClose,
		Removed: removedByTerraform(*g),
		SeenApp: g.ApplicationUid}
}

// closedOutsideOf is closed_outside_terraform for a grant (nil: none found).
func closedOutsideOf(decision types.String, g *webclient.GrantView, ownClose string) types.Bool {
	return types.BoolValue(g != nil && closedOutside(decision.ValueString(), g.Status, closeKey(*g), ownClose, closedByRequester(*g) || removedByTerraform(*g)))
}

func writeDecisionPrivate(ctx context.Context, s privateSetter, p grantDecisionPrivate, diags *diag.Diagnostics) {
	b, _ := json.Marshal(p)
	diags.Append(s.SetKey(ctx, grantDecisionPrivateKey, b)...)
}

func (r *grantDecisionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_access_grant_decision"
	// id, and the identity made from it, follow the grant when a lookup that is unknown in the plan
	// finds another grant at apply (planUnknownLookup).
	resp.ResourceBehavior.MutableIdentity = true
}

func (r *grantDecisionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	// The lookup attributes are set in the configuration (multi-repo), or filled from the grant when
	// the configuration sets grant_id (single repo).
	lookup := func(desc string, v ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: desc, Optional: true, Computed: true, Validators: v,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The topic team's decision about one application's access to a topic in an environment. " +
			"`APPROVED` approves every request from the application, now and later. `DENIED` rejects or revokes, also every later request. " +
			"A reject or revoke in the UI under `APPROVED` lasts only until the next request. Nothing about the grant's status fails a plan. " +
			"Read more: https://registry.terraform.io/providers/Axual/axual/latest/docs/guides/manage-application-access-to-topics",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "`<topic>/<environment>/<access_type>/<application>`. It follows the grant when an update points the block at another grant, for example when the same apply replaces the application. Import accepts it, or a grant UID.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"application": lookup("Application UID or name. The grant is found among the grants on the topic, also before the request exists. " +
				"Set `application`, `topic`, `environment` and `access_type` (multi-repo), or `grant_id` (single repository); with `grant_id` they are filled from the grant."),
			"topic":       lookup("Topic UID. See `application`."),
			"environment": lookup("Environment UID. See `application`."),
			"access_type": lookup("`CONSUMER` or `PRODUCER`. See `application`.", stringvalidator.OneOf("CONSUMER", "PRODUCER")),
			"decision": schema.StringAttribute{
				MarkdownDescription: "`APPROVED` approves every `Pending` request from the application, also one made again after a reject or revoke. " +
					"`DENIED` rejects a `Pending` request and revokes an `Approved` grant. The provider never approves under `DENIED`.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf(decisionApproved, decisionDenied)},
			},
			"reason": schema.StringAttribute{
				MarkdownDescription: "Required when `decision = \"DENIED\"`. Sent only with a reject or revoke, including the revoke when the block is removed; the application team reads it as `decision_reason`. Under `APPROVED` it isn't sent (an approval has no comment).",
				Optional:            true,
			},
			"revoke_on_destroy": schema.BoolAttribute{
				MarkdownDescription: "Default `true`: removing the block revokes an `Approved` grant, like removing an approval did. " +
					"`false`: removing the block only stops managing the decision, and the grant stays as it is. " +
					"To stop managing a decision without revoking, set `false` and apply before removing it; for a whole resource block, a `removed` block " +
					"with `lifecycle { destroy = false }` (Terraform 1.7 or later) works too.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"grant_id": schema.StringAttribute{
				MarkdownDescription: "The grant UID. In a single repository, set it to `axual_application_access_grant.x.id` instead of the four lookup attributes; " +
					"changing it replaces the block. With grant_id, creating an APPROVED decision fails when the grant can't be approved (approve not offered, or the grant is closed). Both together, as `terraform plan -generate-config-out` writes them, must point at the same grant. " +
					"Otherwise the provider fills it in: null until the application team requests access, and it changes when the application is created again.",
				Optional: true,
				Computed: true,
			},
			"closed_outside_terraform": schema.BoolAttribute{
				MarkdownDescription: "`true` when `decision = \"APPROVED\"` and someone other than this decision rejected or revoked the grant, " +
					"for example in the UI: the next request will be approved. Not set when the application team gave up its own access, " +
					"for a close made while the decision was `DENIED`, or for a revoke by a removed decision block. It only reports.",
				Computed: true,
			},
			"application_uid": schema.StringAttribute{
				MarkdownDescription: "The UID of the application this decision matched first: set at create, or by the first refresh that finds a request. " +
					"When `application` is a name and the name now belongs to another application (deleted and created again, maybe by another team), " +
					"the plan doesn't approve its request and warns. To accept the new application, set `application` to its UID. " +
					"A decision written before the application exists trusts the first application with that name.",
				Computed: true,
			},
			"current_status": schema.StringAttribute{
				MarkdownDescription: "The grant's status: `Pending`, `Approved`, `Rejected`, `Revoked`, `Cancelled`, or `Not found` when there is no request that this user can see.",
				Computed:            true,
			},
			"topic_config": linkAttribute("The `axual_topic_config.<name>.id` of the grant's topic and environment. " +
				"Terraform then removes the decision (which revokes the grant) before the topic config. Must be the config of the same topic and environment."),
		},
	}
}

func (r *grantDecisionResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	attr := func(d string) identityschema.StringAttribute {
		return identityschema.StringAttribute{RequiredForImport: true, Description: d}
	}
	resp.IdentitySchema = identityschema.Schema{
		Attributes: map[string]identityschema.Attribute{
			"topic":       attr("Topic UID."),
			"environment": attr("Environment UID."),
			"access_type": attr("CONSUMER or PRODUCER."),
			"application": attr("Application UID or name."),
		},
	}
}

func (r *grantDecisionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var decision, reason, grantID types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("decision"), &decision)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("reason"), &reason)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("grant_id"), &grantID)...)
	lookups := 0
	for _, p := range lookupPaths {
		var v types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, p, &v)...)
		if !v.IsNull() {
			lookups++
		}
	}
	// Both forms together (as `terraform plan -generate-config-out` writes them) are fine when they point
	// at the same grant; the plan checks that.
	switch {
	case !grantID.IsNull() && lookups > 0 && lookups < len(lookupPaths):
		resp.Diagnostics.AddAttributeError(path.Root("grant_id"), "Incomplete lookup attributes",
			"Set grant_id (single repository), or application, topic, environment and access_type (multi-repo). With both, set all four lookup attributes.")
	case grantID.IsNull() && lookups < len(lookupPaths):
		resp.Diagnostics.AddError("Missing lookup attributes",
			"Set all four of application, topic, environment and access_type (multi-repo), or grant_id (single repository).")
	}
	if decision.ValueString() == decisionDenied && !reason.IsUnknown() && strings.TrimSpace(reason.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("reason"), "Missing reason",
			`Set reason when decision = "DENIED". The application team reads it, and the platform refuses a reject or revoke without one.`)
	}
}

// find returns the grant the decision is about, or nil when there is none that this user can see.
// It uses the lookup attributes; a decision moved from an approval or rejection only knows grant_id
// until the first Read.
func (r *grantDecisionResource) find(d grantDecisionData, fresh bool) (*webclient.GrantView, error) {
	if known(d.Topic) && known(d.Environment) && known(d.AccessType) && known(d.Application) {
		grants, err := r.provider.grants.search(d.Topic.ValueString(), d.Environment.ValueString(), d.AccessType.ValueString(), fresh)
		if err != nil {
			return nil, err
		}
		grantID := ""
		if known(d.GrantId) {
			grantID = d.GrantId.ValueString()
		}
		return matchGrant(grants, d.Application.ValueString(), grantID), nil
	}
	if known(d.GrantId) {
		g, err := r.provider.client.GetGrantView(d.GrantId.ValueString())
		if err != nil {
			if isGone(err) || isForbidden(err) {
				return nil, nil
			}
			return nil, err
		}
		return g, nil
	}
	return nil, nil
}

// configHasLookups: the configuration sets the lookup attributes (all four, see ValidateConfig).
func (r *grantDecisionResource) configHasLookups(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) bool {
	var v types.String
	diags.Append(config.GetAttribute(ctx, path.Root("application"), &v)...)
	return !v.IsNull()
}

// lookupsMatchGrant checks a configuration with both grant_id and the lookup attributes: they must point
// at the same grant. It calls the API only on create or when the lookup attributes changed, so a saved
// plan applies with the same result; the apply checks again.
func (r *grantDecisionResource) lookupsMatchGrant(plan, state grantDecisionData, create bool, diags *diag.Diagnostics) bool {
	if !known(plan.GrantId) || unknownLookup(plan) {
		return true
	}
	if !create && plan.Application.Equal(state.Application) && plan.Topic.Equal(state.Topic) &&
		plan.Environment.Equal(state.Environment) && plan.AccessType.Equal(state.AccessType) {
		return true
	}
	g, err := r.provider.client.GetGrantView(plan.GrantId.ValueString())
	if err != nil {
		if isGone(err) || isForbidden(err) {
			return true // the plan reports the grant as not found
		}
		diags.AddError("Failed to read the application access grant", err.Error())
		return false
	}
	if !grantMatchesLookups(*g, plan) {
		diags.AddAttributeError(path.Root("grant_id"), "grant_id and the lookup attributes point at different grants",
			fmt.Sprintf("grant_id %s is %s, but application, topic, environment and access_type are %s. Remove grant_id or the lookup attributes, or make them agree.",
				g.Uid, compositeDecisionID(grantDecisionData{Topic: types.StringValue(g.TopicUid), Environment: types.StringValue(g.EnvironmentUid),
					AccessType: types.StringValue(g.AccessType), Application: types.StringValue(firstNonEmptyString(g.ApplicationName, g.ApplicationUid))}),
				compositeDecisionID(plan)))
		return false
	}
	return true
}

// grantMatchesLookups: the grant is the one the lookup attributes describe. The application is a name or a UID.
func grantMatchesLookups(g webclient.GrantView, d grantDecisionData) bool {
	app := d.Application.ValueString()
	return g.TopicUid == d.Topic.ValueString() && g.EnvironmentUid == d.Environment.ValueString() &&
		strings.EqualFold(g.AccessType, d.AccessType.ValueString()) &&
		(strings.EqualFold(app, g.ApplicationName) || strings.EqualFold(app, g.ApplicationUid))
}

func known(v types.String) bool { return !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" }

func isForbidden(err error) bool {
	return err != nil && strings.Contains(err.Error(), "403")
}

func (r *grantDecisionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var d grantDecisionData
	resp.Diagnostics.Append(req.State.Get(ctx, &d)...)
	if resp.Diagnostics.HasError() {
		return
	}
	g, err := r.find(d, false)
	if err != nil {
		resp.Diagnostics.AddError("Failed to find the application access grant", err.Error())
		return
	}
	d.CurrentStatus, d.GrantId = types.StringValue(statusNotFound), types.StringNull()
	if g != nil {
		d.CurrentStatus, d.GrantId = types.StringValue(g.Status), types.StringValue(g.Uid)
		if !known(d.ApplicationUid) && g.ApplicationUid != "" {
			d.ApplicationUid = types.StringValue(g.ApplicationUid) // the first application found; never changed by Read
		}
		if app := d.Application.ValueString(); app != "" && !strings.EqualFold(app, g.ApplicationUid) && g.ApplicationName != "" && !strings.EqualFold(app, g.ApplicationName) {
			resp.Diagnostics.AddWarning(fmt.Sprintf("Application %q is now named %q", app, g.ApplicationName),
				fmt.Sprintf("The decision still finds its grant (%s). Update application to %q, or to the application UID %s.", g.Uid, g.ApplicationName, g.ApplicationUid))
		}
		// A decision moved from an approval or rejection only knows the grant UID: MoveState runs
		// before the provider is configured, so the lookup attributes and id are filled here.
		fillUnknown(&d.Topic, g.TopicUid)
		fillUnknown(&d.Environment, g.EnvironmentUid)
		fillUnknown(&d.AccessType, g.AccessType)
		fillUnknown(&d.Application, firstNonEmptyString(g.ApplicationName, g.ApplicationUid))
		if !known(d.Id) && known(d.Topic) {
			d.Id = types.StringValue(compositeDecisionID(d))
		}
	}
	var own string
	if req.Private != nil {
		own = readDecisionPrivate(ctx, req.Private).OwnClose
	}
	own = adoptClose(d.Decision.ValueString(), g, own)
	d.ClosedOutside = closedOutsideOf(d.Decision, g, own)
	if resp.Private != nil { // nil when `terraform query` reads a found resource
		writeDecisionPrivate(ctx, resp.Private, observed(g, own), &resp.Diagnostics)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &d)...)
	r.setIdentity(ctx, d, resp.Identity, &resp.Diagnostics)
}

func (r *grantDecisionResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.provider.grants == nil {
		return // provider not configured yet (validate)
	}
	var state grantDecisionData
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if req.Plan.Raw.IsNull() {
		// A removed block revokes at apply, also when another block for the same grant is added in this
		// plan (a renamed for_each key without moved): the new block finds the grant Approved and keeps
		// it, then the removal revokes it. The decision planned later of the two fails the plan.
		if revokesOnDestroy(state) {
			if other := r.provider.grants.remove(state.GrantId.ValueString(), state.Id.ValueString()); other.id != "" {
				resp.Diagnostics.AddError(removedAndApproved(r.label(state, nil), state.Id.ValueString()))
				return
			}
		}
		if state.CurrentStatus.ValueString() == "Approved" {
			if state.RevokeOnDestroy.ValueBool() {
				resp.Diagnostics.AddWarning(fmt.Sprintf("Removing the decision revokes %s", r.label(state, nil)),
					fmt.Sprintf("revoke_on_destroy = true: the apply revokes the grant with the reason %q.", destroyReason(state)))
			} else {
				resp.Diagnostics.AddWarning(fmt.Sprintf("Removing the decision leaves %s Approved", r.label(state, nil)),
					"revoke_on_destroy = false: the grant stays Approved, and nobody manages it. To revoke, set decision = \"DENIED\" (with a reason), "+
						"or remove revoke_on_destroy = false, and apply before removing the block.")
			}
		}
		return
	}
	var plan grantDecisionData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.checkLinks(plan, state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	create := req.State.Raw.IsNull()
	p := readDecisionPrivate(ctx, req.Private)

	// grant_id form (single repository): the configuration names the grant. Pointing at another grant
	// replaces the block, and the lookup attributes are filled from the grant at apply.
	var configGrantID types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("grant_id"), &configGrantID)...)
	byGrant := !configGrantID.IsNull()
	bothForms := byGrant && r.configHasLookups(ctx, req.Config, &resp.Diagnostics)
	if byGrant && !create && !configGrantID.Equal(state.GrantId) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("grant_id"))
		r.warnOldGrant(state, resp)
		create = true
	}
	if byGrant && create && !bothForms {
		plan.Application, plan.Topic, plan.Environment, plan.AccessType = types.StringUnknown(), types.StringUnknown(), types.StringUnknown(), types.StringUnknown()
	}
	if bothForms && !r.lookupsMatchGrant(plan, state, create, &resp.Diagnostics) {
		return
	}

	// The grant this plan is about. On create or after a lookup change, look it up; otherwise use only
	// what Read stored. Terraform plans again when it applies a saved plan, so an update plan must not
	// depend on a new API call: the same state must give the same plan. The apply looks the grant up
	// itself and fails before acting when it changed.
	lookupChanged := !create && !byGrant && (!plan.Application.Equal(state.Application) || !plan.Topic.Equal(state.Topic) ||
		!plan.Environment.Equal(state.Environment) || !plan.AccessType.Equal(state.AccessType))
	var g *webclient.GrantView
	status := state.CurrentStatus.ValueString()
	if create || lookupChanged {
		if lookupChanged && unknownLookup(plan) {
			r.planUnknownLookup(ctx, &plan, state, resp)
			return
		}
		if (byGrant && configGrantID.IsUnknown()) || (!byGrant && unknownLookup(plan)) {
			r.planUnknown(ctx, &plan, resp, create, byGrant)
			return
		}
		var err error
		if g, err = r.find(plan, false); err != nil {
			resp.Diagnostics.AddError("Failed to find the application access grant", err.Error())
			return
		}
		status = statusNotFound
		if g != nil {
			status = g.Status
		}
	}

	repointed := false
	if lookupChanged {
		// Replace only when the edit points at another grant. Name to UID of the same application
		// stays in place.
		if g == nil || !known(state.GrantId) || g.Uid != state.GrantId.ValueString() {
			gone, ok := r.grantGone(state, &resp.Diagnostics)
			if !ok {
				return
			}
			if !gone {
				resp.RequiresReplace = append(resp.RequiresReplace, lookupPaths...)
				r.warnOldGrant(state, resp)
				repointed = true
			}
			// Old grant gone: update in place, so the apply keeps the action planUnknownLookup planned.
			create = true
		} else {
			// The same grant: plan from the state like any update, so a saved plan applies with the
			// same values. The lookup only decided between replace and update.
			g, status = nil, state.CurrentStatus.ValueString()
		}
	}
	if create {
		plan.Id = types.StringUnknown()
		if !unknownLookup(plan) {
			plan.Id = types.StringValue(compositeDecisionID(plan))
		}
	}

	if create {
		p.OwnClose = ""
	}
	if g != nil { // looked up in this plan
		p = observed(g, p.OwnClose)
	} else if known(state.GrantId) {
		g = &webclient.GrantView{Uid: state.GrantId.ValueString(), Status: status, ProcessedBy: p.ClosedBy}
	}
	out := decide(decisionInput{
		Status:   status,
		Decision: plan.Decision.ValueString(),
		Reopened: status == "Pending" && p.Reopened,
	})
	if p.Known {
		out = withOffer(out, status, p.CanApprove)
	}
	// application_uid: unknown on create (the apply sets it), otherwise from the state, or the new UID
	// when application is set to it (that confirms another application).
	other := !create && otherApplication(state.ApplicationUid.ValueString(), p.SeenApp, plan.Application.ValueString())
	plan.ApplicationUid = state.ApplicationUid
	switch {
	case create:
		plan.ApplicationUid = types.StringUnknown()
	case p.SeenApp != "" && strings.EqualFold(plan.Application.ValueString(), p.SeenApp):
		plan.ApplicationUid = types.StringValue(p.SeenApp)
	}
	if other && (out.Action == actionApprove || out.Warning == warnApproveNotOffered) {
		out = decisionOutcome{PlannedStatus: status} // reject and revoke still run: the safe side
	}
	plan.CurrentStatus = types.StringValue(out.PlannedStatus)
	// Planned from the state and private state only, like current_status: a flip from DENIED to
	// APPROVED can change it, and a saved plan must apply with the same value.
	closed := closedOutside(plan.Decision.ValueString(), out.PlannedStatus, p.CloseKey, p.OwnClose, p.ByRequester || p.Removed)
	plan.ClosedOutside = types.BoolValue(closed)
	if !byGrant {
		plan.GrantId = types.StringNull()
		if g != nil {
			plan.GrantId = types.StringValue(g.Uid)
		}
	}
	if create {
		// The request can arrive or change between a saved plan and its apply, and Terraform checks the
		// apply's plan against the saved one. So a new block only warns what it will do.
		plan.CurrentStatus, plan.ClosedOutside = types.StringUnknown(), types.BoolUnknown()
		if !byGrant {
			plan.GrantId = types.StringUnknown()
		}
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)

	if g != nil {
		// A new block that sets only grant_id has no id until the apply; it claims under its grant_id.
		claimID := "grant_id " + g.Uid
		if known(plan.Id) {
			claimID = plan.Id.ValueString()
		}
		other := r.provider.grants.claim(g.Uid, claimID, plan.Decision.ValueString())
		switch {
		case other.decision != "" && other.decision != plan.Decision.ValueString():
			resp.Diagnostics.AddError(fmt.Sprintf("Two decisions on %s disagree", r.label(plan, g)),
				fmt.Sprintf("The decision with id %q says %s and the one with id %q says %s, for the same grant. The result would depend on the order of the apply. "+
					"Keep one of them.", other.id, other.decision, claimID, plan.Decision.ValueString()))
			return
		case other.id != "":
			resp.Diagnostics.AddWarning(fmt.Sprintf("Two decisions manage %s", r.label(plan, g)),
				fmt.Sprintf("The decisions with id %q and %q point at the same grant, with the same decision. Keep one of them.", other.id, claimID))
		}
		if removedID := r.provider.grants.removed(g.Uid); removedID != "" && plan.Decision.ValueString() == decisionApproved {
			resp.Diagnostics.AddError(removedAndApproved(r.label(plan, g), removedID))
			return
		}
	}
	r.warn(plan, g, status, out, p, closed, create, create || !plan.Decision.Equal(state.Decision), byGrant, repointed, resp)
	if other {
		r.warnOtherApplication(plan, state, g, status, p.SeenApp, resp)
	}
}

// removedAndApproved is the error for a plan that removes a decision or an approval (which revokes the
// grant) and has another APPROVED decision for the same grant. removedID is the removed block's id, or
// approvalRemoval. Terraform shows the addresses next to the error.
func removedAndApproved(label, removedID string) (string, string) {
	fix := "If the block that approves is new in this plan (a renamed for_each key, or a block moved into a module), add a moved block from the old address to the new one. " +
		"If both blocks are already in the state, remove the old one from the state only (terraform state rm '<old address>'), " +
		"or set revoke_on_destroy = false on it and apply before you remove it."
	if removedID == approvalRemoval {
		fix = "To replace the approval with the decision, add a moved block from the approval to the decision (Terraform 1.8 or later); " +
			"on Terraform 1.7, a removed block for the approval and an import block for the decision. " +
			"If both blocks are already in the state, remove the approval from the state only: terraform state rm '<approval address>'."
	}
	return fmt.Sprintf("A block for %s is removed and another one approves it", label),
		"This plan removes a block for the grant, which revokes it at apply, and another block with decision = \"APPROVED\" is for the same grant. " +
			"The grant can end Revoked: the other block keeps or approves it, then the removal revokes it. " + fix
}

// warnOtherApplication warns that the decision's name now belongs to another application than the one
// it matched first, and how to accept or refuse it.
func (r *grantDecisionResource) warnOtherApplication(plan, state grantDecisionData, g *webclient.GrantView, status, seen string, resp *resource.ModifyPlanResponse) {
	owners := ""
	if a := r.provider.grants.application(seen); a.owners != "" {
		owners = fmt.Sprintf(", owned by group %q", a.owners)
	}
	summary := fmt.Sprintf("%s is another application now; this apply doesn't approve it", r.label(plan, g))
	if status == "Approved" {
		summary = fmt.Sprintf("%s is another application now, approved outside this decision", r.label(plan, g))
	}
	resp.Diagnostics.AddWarning(summary,
		fmt.Sprintf("The decision matched application %s first. The name %q now belongs to application %s%s: it was deleted and created again, maybe by another team. "+
			"To accept it, set application to %q (an in-place change). To refuse it, set decision = \"DENIED\" with a reason.",
			state.ApplicationUid.ValueString(), plan.Application.ValueString(), seen, owners, seen))
}

// planUnknownLookup plans a block whose lookup is known only at apply (for example the UID of an
// application that this apply replaces). With a grant in the state it is an update with id unknown:
// a replace could revoke a grant that the new value still finds. Without one it is a replace.
// Not covered: a new target while the old grant still exists ends in "inconsistent final plan", as before.
func (r *grantDecisionResource) planUnknownLookup(ctx context.Context, plan *grantDecisionData, state grantDecisionData, resp *resource.ModifyPlanResponse) {
	if !known(state.GrantId) {
		resp.RequiresReplace = append(resp.RequiresReplace, lookupPaths...)
		r.planUnknown(ctx, plan, resp, true, false)
		return
	}
	plan.Id = types.StringUnknown()
	r.planUnknown(ctx, plan, resp, false, false)
}

// grantGone reports whether the grant in the state no longer exists. ok is false after an error. Without a grant in the state, it isn't gone: there was none.
func (r *grantDecisionResource) grantGone(state grantDecisionData, diags *diag.Diagnostics) (gone, ok bool) {
	if !known(state.GrantId) {
		return false, true
	}
	_, err := r.provider.client.GetGrantView(state.GrantId.ValueString())
	switch {
	case isGone(err):
		return true, true
	case err == nil || isForbidden(err):
		// A grant this user can't read may still be Approved: replace, as before.
		return false, true
	}
	diags.AddError("Failed to read the application access grant", err.Error())
	return false, false
}

// planUnknown plans a decision whose grant can't be known yet, for example a single repository
// that creates the application and the grant in the same apply.
func (r *grantDecisionResource) planUnknown(ctx context.Context, plan *grantDecisionData, resp *resource.ModifyPlanResponse, create, byGrant bool) {
	if create {
		plan.Id = types.StringUnknown()
	}
	plan.ApplicationUid = types.StringUnknown()
	plan.CurrentStatus, plan.ClosedOutside = types.StringUnknown(), types.BoolUnknown()
	if !byGrant {
		plan.GrantId = types.StringUnknown()
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, plan)...)
}

// warnWaiting gives one warning for the decisions of a topic, environment and access type that wait
// for a request.
func (r *grantDecisionResource) warnWaiting(plan grantDecisionData, resp *resource.ModifyPlanResponse) {
	topic, environment, accessType := plan.Topic.ValueString(), plan.Environment.ValueString(), plan.AccessType.ValueString()
	names := r.provider.grants.waiting(topic+"/"+environment+"/"+accessType, plan.Application.ValueString())
	if names == nil {
		return // another decision of this group warns
	}
	env := r.provider.grants.environment(environment)
	envName := environment
	if env != nil {
		envName = env.Name
	}
	where := fmt.Sprintf("%s (%s, %s)", firstNonEmptyString(r.provider.grants.topicName(topic), topic), envName, accessType)
	summary := fmt.Sprintf("%d decisions on %s wait for a request: %s", len(names), where, strings.Join(names, ", "))
	if len(names) == 1 {
		summary = fmt.Sprintf("%s on %s waits for a request", names[0], where)
	}
	detail := "No request found that this user can see. The application team may not have requested access yet; the topic repository's next apply after the request approves it."
	if r.provider.grants.hidesPrivateRequests() {
		cause := "If an application is private, its request may exist: before Platform Manager 15.0.3 a topic owner can't see the requests of private applications."
		if env != nil && strings.EqualFold(env.Visibility, "Private") {
			cause = fmt.Sprintf("Environment %s is private: before Platform Manager 15.0.3 a topic owner can't see any request in a private environment.", env.Name)
		}
		detail = cause + " Approve such a request in the UI, or upgrade to 15.0.3 or later. " +
			"Otherwise the application team hasn't requested access yet; the topic repository's next apply after the request approves it."
	}
	resp.Diagnostics.AddWarning(summary, detail+" "+iamHiddenRequests)
}

// iamHiddenRequests names the other cause of a request the topic owner can't see: before 17.0.0,
// Platform Manager's grant search reads the stored member list of the owner group, so a member who is in
// an IAM-managed group only through the IAM gets no grants (the single GET and the actions use the token
// and work). The 17.0.0 search (findSummariesByAttributes) uses the token groups.
const iamHiddenRequests = "If the topic's owner group is managed in an IAM and this user is a member only through the IAM, " +
	"Platform Manager before 17.0.0 doesn't return the group's requests in its grant search (a known Platform Manager issue, fixed in 17.0.0). " +
	"Run the topic repository as a service account, set grant_id, or approve in the UI."

// warnOldGrant warns, for a block that is replaced because it points at another grant, that the old
// grant keeps its access.
func (r *grantDecisionResource) warnOldGrant(state grantDecisionData, resp *resource.ModifyPlanResponse) {
	if state.CurrentStatus.ValueString() == "Approved" && !state.RevokeOnDestroy.ValueBool() {
		resp.Diagnostics.AddWarning(fmt.Sprintf("The old grant %s stays Approved", r.label(state, nil)),
			"This change points the decision at another grant, so the block is replaced and the old grant is no longer managed. "+
				"revoke_on_destroy = false. To remove its access, set decision = \"DENIED\" on it in an earlier PR, or remove revoke_on_destroy = false.")
	}
}

func (r *grantDecisionResource) warn(plan grantDecisionData, g *webclient.GrantView, status string, out decisionOutcome, p grantDecisionPrivate,
	closed, create, decisionChanged, byGrant, repointed bool, resp *resource.ModifyPlanResponse) {
	name := r.label(plan, g)
	closedBy := "someone other than the application team"
	if p.ClosedBy != "" {
		closedBy = p.ClosedBy
	}
	if status == statusNotFound && known(plan.Application) && !r.provider.grants.application(plan.Application.ValueString()).found {
		app := plan.Application.ValueString()
		detail := fmt.Sprintf("The decision %s finds no application %q that this user can see. Check the name, or wait for the application team to create it. "+
			"A private application is visible only to its owners and viewers.", name, app)
		if r.provider.grants.hidesPrivateRequests() {
			detail += " Before Platform Manager 15.0.3 a topic owner also can't see the requests of a private application: approve such a request in the UI, or upgrade."
		}
		resp.Diagnostics.AddWarning(fmt.Sprintf("No application named %q found (yet)", app), detail)
		return
	}
	// An approval names the application's owner group: a decision by name approves whoever owns an
	// application with that name.
	owners := ""
	if out.Action == actionApprove || out.Warning == warnApproveNotOffered {
		app := plan.Application.ValueString()
		if g != nil && g.ApplicationUid != "" {
			app = g.ApplicationUid
		}
		if a := r.provider.grants.application(app); a.owners != "" {
			owners = fmt.Sprintf(" The application is owned by group %q.", a.owners)
		}
	}
	switch out.Warning {
	case warnWaitingForRequest:
		r.warnWaiting(plan, resp)
	case warnApprovedAgain:
		resp.Diagnostics.AddWarning(fmt.Sprintf("%s was closed by %s and requested again; decision = APPROVED approves it", name, closedBy),
			"decision = \"APPROVED\" approves every request from this application. To keep the grant closed, set decision = \"DENIED\" with a reason."+owners)
	case warnApproveNotOffered:
		result, fix := "This apply doesn't approve it.", "or apply the topic repository with a user that may approve."
		if byGrant && create {
			result = "With grant_id the apply fails, and what depends on the decision isn't created."
			fix = "or apply with a user that may approve, then apply again."
		}
		resp.Diagnostics.AddWarning(fmt.Sprintf("%s: the platform doesn't offer approve to this user now", name),
			"The grant has no \"approve\" link for the signed-in user. "+result+" Possible reasons: the user doesn't own the topic, "+
				"or self-approval is disabled on the instance and this user made the request. Approve it in the UI as another topic owner, "+
				fix+owners)
	case warnDeniedAgain:
		resp.Diagnostics.AddWarning(fmt.Sprintf("%s asked again; DENIED rejects it again", name),
			fmt.Sprintf("The application team requested access again. decision = \"DENIED\" rejects this request with the reason %q. "+
				"To give access instead, change decision to \"APPROVED\" before this apply: the request is then approved. "+
				"Once it is rejected, the application team has to ask again.", plan.Reason.ValueString()))
	case warnClosed:
		if byGrant && create {
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s is %s; the apply fails", name, out.PlannedStatus),
				"With grant_id a new decision = \"APPROVED\" fails on a closed grant, so what depends on it isn't created. "+
					"Ask for access again (request_again on the grant), then apply again.")
		} else if closed {
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s is %s (by %s), the next request will be approved", name, out.PlannedStatus, closedBy),
				"The grant was closed outside Terraform (closed_outside_terraform = true), but decision = \"APPROVED\" approves every request from this application. "+
					"To keep it closed, set decision = \"DENIED\" with a reason.")
		} else if p.Removed && out.PlannedStatus == "Revoked" {
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s was revoked by a removed decision block", name),
				"A decision for this grant was removed from Terraform in an earlier apply, and that revoked it. "+
					"decision = \"APPROVED\" approves the next request. If the revoke was on purpose, set decision = \"DENIED\" with a reason. "+
					"If not, tell the application team to ask again with request_again: nothing in their repository says the revoke was a mistake.")
		} else if decisionChanged {
			// Without this, a flip to APPROVED on a closed grant shows only the attribute change.
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s is %s; this apply doesn't change it", name, out.PlannedStatus),
				"It is approved when the application team requests access again (request_again, or adding its grant back).")
		}
	}
	if (out.Action == actionApprove && out.Warning != warnApprovedAgain) || (create && out.Action != actionNone) {
		done := map[string]string{actionApprove: "approved", actionReject: "rejected", actionRevoke: "revoked"}[out.Action]
		if repointed {
			// Terraform also plans this again at apply, where it stops when the plan was an update.
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s will be %s when the block is replaced", name, done),
				fmt.Sprintf("The grant is %s now.%s The decision points at another grant, so the block is replaced. "+
					"If the new value was known only at apply (for example the UID of an application that this apply creates), "+
					"Terraform stops instead with \"Provider produced inconsistent final plan\": the decision is not changed, and the next apply replaces it.",
					status, owners))
		} else {
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s will be %s by this apply", name, done),
				fmt.Sprintf("The grant is %s now.%s", status, owners))
		}
	}

	// Approve is strict (withOffer); reject and revoke are tried anyway.
	if (out.Action == actionReject || out.Action == actionRevoke) && p.Known {
		offered := map[string]bool{actionReject: p.CanDeny, actionRevoke: p.CanRevoke}[out.Action]
		if !offered {
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s: the platform doesn't offer %s to this user now", name, out.Action),
				"The grant has no \""+out.Action+"\" link for the signed-in user. Possible reasons: the user doesn't own the topic, or self-approval is disabled on the instance and this user made the request. The apply still tries.")
		}
	}

	// Not on every plan: on create (also a changed environment, which replaces the block), when decision
	// changes, and when the apply acts, which in an Auto environment means the platform approved a new
	// request and this apply revokes it again.
	if plan.Decision.ValueString() == decisionDenied && known(plan.Environment) && (decisionChanged || out.Action != actionNone) {
		if env := r.provider.grants.environment(plan.Environment.ValueString()); env != nil && strings.EqualFold(env.AuthorizationIssuer, "Auto") {
			resp.Diagnostics.AddWarning(fmt.Sprintf("%s: DENIED doesn't last in an Auto environment", name),
				"In an Auto environment the platform approves every new request straight away. Use a Stream owner environment for the topic team to decide.")
		}
	}
}

// label names the decision's grant in messages: "Log Scraper (CONSUMER on logs, dev)".
func (r *grantDecisionResource) label(d grantDecisionData, g *webclient.GrantView) string {
	v := webclient.GrantView{ApplicationName: d.Application.ValueString(), AccessType: d.AccessType.ValueString(),
		TopicUid: d.Topic.ValueString(), EnvironmentUid: d.Environment.ValueString()}
	if g != nil && g.ApplicationName != "" {
		v = *g
	} else if r.provider.grants != nil && known(d.Topic) && known(d.Environment) && known(d.AccessType) {
		if grants, err := r.provider.grants.search(d.Topic.ValueString(), d.Environment.ValueString(), d.AccessType.ValueString(), false); err == nil {
			for _, found := range grants {
				if found.Uid == d.GrantId.ValueString() || strings.EqualFold(found.ApplicationUid, d.Application.ValueString()) || strings.EqualFold(found.ApplicationName, d.Application.ValueString()) {
					v = found
					break
				}
			}
		}
	}
	if v.TopicName == "" && r.provider.grants != nil && known(d.Topic) {
		v.TopicName = r.provider.grants.topicName(d.Topic.ValueString())
	}
	if v.EnvironmentName == "" && r.provider.grants != nil && known(d.Environment) {
		if env := r.provider.grants.environment(d.Environment.ValueString()); env != nil {
			v.EnvironmentName = env.Name
		}
	}
	if v.ApplicationName == "" {
		v.ApplicationName = d.GrantId.ValueString()
	}
	return grantName(v)
}

func (r *grantDecisionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan grantDecisionData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	byGrant := configSetsGrantID(ctx, req.Config, &resp.Diagnostics)
	r.checkLinks(plan, grantDecisionData{}, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, plan, grantDecisionData{}, true, byGrant, grantDecisionPrivate{}, &resp.State, resp.Private, resp.Identity, &resp.Diagnostics)
}

func (r *grantDecisionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state grantDecisionData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	byGrant := configSetsGrantID(ctx, req.Config, &resp.Diagnostics)
	r.checkLinks(plan, state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, plan, state, false, byGrant, readDecisionPrivate(ctx, req.Private), &resp.State, resp.Private, resp.Identity, &resp.Diagnostics)
}

// checkLinks checks a new or changed topic_config. With only grant_id, the topic and environment come
// from the grant; when it can't be read, the apply reports that.
func (r *grantDecisionResource) checkLinks(plan, state grantDecisionData, diags *diag.Diagnostics) {
	id, ok := linkToCheck(plan.TopicConfig, state.TopicConfig)
	if !ok {
		return
	}
	topic, env := plan.Topic.ValueString(), plan.Environment.ValueString()
	if !known(plan.Topic) || !known(plan.Environment) {
		if !known(plan.GrantId) {
			return
		}
		g, err := r.provider.client.GetGrantView(plan.GrantId.ValueString())
		if err != nil {
			linkReadError(path.Root("grant_id"), "Access grant", plan.GrantId.ValueString(), err, diags)
			return
		}
		topic, env = g.TopicUid, g.EnvironmentUid
	}
	checkTopicConfigLink(r.provider, path.Root("topic_config"), id, topic, env, diags)
}

// configSetsGrantID: the configuration sets grant_id (single repository).
func configSetsGrantID(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) bool {
	var grantID types.String
	diags.Append(config.GetAttribute(ctx, path.Root("grant_id"), &grantID)...)
	return !grantID.IsNull()
}

// apply looks the grant up again, checks that it is still what the plan was made from, runs the
// action the rules ask for, and stores the result. byGrant is the grant_id form: there a new APPROVED
// decision gates what references its grant_id (access_grants), so its create fails when the grant can't be approved.
// Only the create: later the decision warns, as Terraform doesn't call the provider when the plan has
// no change, and the resources that depend on it exist by then.
func (r *grantDecisionResource) apply(ctx context.Context, plan, state grantDecisionData, create, byGrant bool, p grantDecisionPrivate,
	out *tfsdk.State, private privateSetter, identity *tfsdk.ResourceIdentity, diags *diag.Diagnostics) {
	g, err := r.find(plan, true)
	if err != nil {
		diags.AddError("Failed to find the application access grant", err.Error())
		return
	}
	status := statusNotFound
	if g != nil {
		status = g.Status
		fillUnknown(&plan.Topic, g.TopicUid)
		fillUnknown(&plan.Environment, g.EnvironmentUid)
		fillUnknown(&plan.AccessType, g.AccessType)
		fillUnknown(&plan.Application, firstNonEmptyString(g.ApplicationName, g.ApplicationUid))
	}
	if g == nil && unknownLookup(plan) {
		// grant_id form: the lookup attributes and id come from the grant.
		diags.AddError("Application access grant not found",
			fmt.Sprintf("No application access grant %s that this user can see. Check grant_id.", plan.GrantId.ValueString()))
		return
	}
	if plan.Id.IsUnknown() {
		plan.Id = types.StringValue(compositeDecisionID(plan))
	}
	// grant_id and the lookup attributes together: the lookup found another grant than grant_id.
	if create && g != nil && known(plan.GrantId) && g.Uid != plan.GrantId.ValueString() {
		diags.AddError("grant_id and the lookup attributes point at different grants",
			fmt.Sprintf("grant_id is %s, but the lookup attributes find grant %s. Nothing was changed.", plan.GrantId.ValueString(), g.Uid))
		return
	}
	// An update planned for another grant: the plan made again at apply found the old grant gone, so act
	// as a new block. If the old grant is there now, act on nothing.
	if !create && !byGrant && plan.CurrentStatus.IsUnknown() && lookupsDiffer(plan, state) &&
		(g == nil || !known(state.GrantId) || g.Uid != state.GrantId.ValueString()) {
		gone, ok := r.grantGone(state, diags)
		if !ok {
			return
		}
		if !gone {
			diags.AddError("The grant changed between plan and apply",
				fmt.Sprintf("The plan was made when grant %s was gone, but it is there now. Nothing was changed. Run plan again.", state.GrantId.ValueString()))
			return
		}
		create = true
	}
	// Another grant matches now (for example the application was deleted and a new one with the same
	// name requested access): the plan was about the old one, so act on nothing.
	if !create && g != nil && known(state.GrantId) && g.Uid != state.GrantId.ValueString() {
		diags.AddError("The grant changed between plan and apply",
			fmt.Sprintf("The plan was made for grant %s; the decision now finds grant %s. Nothing was changed. Run plan again.", state.GrantId.ValueString(), g.Uid))
		return
	}
	// An existing block was planned from the state Read stored. If the grant changed since, the plan
	// may no longer fit (for example approved in the UI after a DENIED plan), so act on nothing. When
	// it already reached the planned status (for example the application team revoked it itself
	// before a planned revoke), there is nothing left to do.
	if !create && status != state.CurrentStatus.ValueString() {
		if known(plan.CurrentStatus) && status == plan.CurrentStatus.ValueString() {
			diags.AddWarning(fmt.Sprintf("%s was already %s", r.label(plan, g), status),
				"The grant changed after the plan, to the planned status. Nothing was changed.")
			plan.GrantId = types.StringValue(g.Uid)
			if plan.ApplicationUid.IsUnknown() {
				plan.ApplicationUid = types.StringValue(g.ApplicationUid)
			}
			own := adoptClose(plan.Decision.ValueString(), g, p.OwnClose)
			plan.ClosedOutside = closedOutsideOf(plan.Decision, g, own)
			r.store(ctx, plan, g, own, out, private, identity, diags)
			return
		}
		diags.AddError("The grant changed between plan and apply",
			fmt.Sprintf("The plan was made when the grant was %q; it is now %q. Nothing was changed. Run plan again.",
				state.CurrentStatus.ValueString(), status))
		return
	}
	// The same status, but closed again since the plan (for example rejected in the UI and requested
	// again): the plan's closed_outside_terraform may no longer fit.
	if !create && g != nil && p.Known && p.CloseKey != closeKey(*g) {
		diags.AddError("The grant changed between plan and apply",
			fmt.Sprintf("The grant is still %q, but it was closed and requested again since the plan. Nothing was changed. Run plan again.", status))
		return
	}
	own := p.OwnClose
	if create {
		own = ""
	}
	o := decide(decisionInput{
		Status:   status,
		Decision: plan.Decision.ValueString(),
		Reopened: g != nil && reopened(*g),
	})
	if g != nil {
		o = withOffer(o, status, g.CanApprove)
	}
	if create && byGrant && o.Warning == warnApproveNotOffered {
		diags.AddError(fmt.Sprintf("%s: the platform doesn't offer approve to this user", r.label(plan, g)),
			"The grant is Pending and has no \"approve\" link for the signed-in user, so it isn't approved. With grant_id the decision fails, "+
				"so resources that reference its grant_id (access_grants) or depend on it aren't created or changed. Possible reasons: the user doesn't own the topic, "+
				"or self-approval is disabled on the instance and this user made the request. Approve it in the UI as another topic owner, "+
				"or apply with a user that may approve, then apply again.")
		return
	}
	if create && byGrant && o.Warning == warnClosed {
		diags.AddError(fmt.Sprintf("%s is %s", r.label(plan, g), status),
			fmt.Sprintf("The grant is %s, so decision = \"APPROVED\" can't approve it now. With grant_id the decision fails, "+
				"so resources that reference its grant_id (access_grants) or depend on it aren't created. Ask for access again (request_again on the grant), then apply again.", status))
		return
	}
	planned := plan.CurrentStatus
	if !create && known(planned) && planned.ValueString() == status {
		// The plan has no status change (for example approve wasn't offered then): act on nothing
		// the plan didn't show.
		o.Action = actionNone
	}
	switch o.Action {
	case actionApprove:
		tflog.Info(ctx, fmt.Sprintf("Approving grant %s", g.Uid))
		err = r.provider.client.ApproveGrant(g.Uid)
	case actionReject, actionRevoke:
		tflog.Info(ctx, fmt.Sprintf("Denying grant %s (%s)", g.Uid, o.Action))
		err = r.provider.client.RevokeOrDenyGrant(g.Uid, plan.Reason.ValueString())
	}
	if err != nil {
		diags.AddError(fmt.Sprintf("Failed to %s %s", o.Action, grantName(*g)), err.Error())
		return
	}
	plan.CurrentStatus = types.StringValue(statusNotFound)
	if plan.GrantId.IsUnknown() {
		plan.GrantId = types.StringNull()
	}
	if g != nil {
		if o.Action != actionNone {
			if fresh, err := r.provider.client.GetGrantView(g.Uid); err == nil {
				g = fresh
			}
		}
		plan.CurrentStatus, plan.GrantId = types.StringValue(g.Status), types.StringValue(g.Uid)
		if o.Action == actionReject || o.Action == actionRevoke {
			own = closeKey(*g)
		}
	}
	if plan.ApplicationUid.IsUnknown() {
		plan.ApplicationUid = types.StringNull()
		switch {
		case g != nil && g.ApplicationUid != "":
			plan.ApplicationUid = types.StringValue(g.ApplicationUid)
		case g == nil && known(plan.Application):
			// No request yet: pin the application that has the name now, so a later one with the same
			// name isn't approved. Nothing when it doesn't exist yet (or isn't visible): the first
			// refresh that finds a request pins it.
			if a := r.provider.grants.application(plan.Application.ValueString()); a.uid != "" {
				plan.ApplicationUid = types.StringValue(a.uid)
			}
		}
	}
	if known(planned) && planned.ValueString() != plan.CurrentStatus.ValueString() {
		diags.AddError("The grant changed during the apply",
			fmt.Sprintf("The plan expected status %q, but the grant is now %q. Run plan again.", planned.ValueString(), plan.CurrentStatus.ValueString()))
		return
	}
	own = adoptClose(plan.Decision.ValueString(), g, own)
	plan.ClosedOutside = closedOutsideOf(plan.Decision, g, own)
	r.store(ctx, plan, g, own, out, private, identity, diags)
}

// store saves the result of an apply, with the key of the decision's own last close.
func (r *grantDecisionResource) store(ctx context.Context, plan grantDecisionData, g *webclient.GrantView, ownClose string,
	out *tfsdk.State, private privateSetter, identity *tfsdk.ResourceIdentity, diags *diag.Diagnostics) {
	diags.Append(out.Set(ctx, &plan)...)
	if private != nil {
		writeDecisionPrivate(ctx, private, observed(g, ownClose), diags)
	}
	r.setIdentity(ctx, plan, identity, diags)
}

func (r *grantDecisionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state grantDecisionData
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !state.RevokeOnDestroy.ValueBool() {
		return
	}
	g, err := r.find(state, true)
	if err != nil {
		resp.Diagnostics.AddError("Failed to find the application access grant", err.Error())
		return
	}
	if g != nil && g.Status == "Approved" {
		if err := r.provider.client.RevokeOrDenyGrant(g.Uid, destroyReason(state)); err != nil {
			// Revoked or deleted at the same time by another resource in this destroy, for example the grant.
			if now, getErr := r.provider.client.GetGrantView(g.Uid); isGone(getErr) || (getErr == nil && now.IsClosed()) {
				return
			}
			resp.Diagnostics.AddError(fmt.Sprintf("Failed to revoke %s", grantName(*g)), err.Error())
		}
	}
}

// lookupsDiffer: the plan's application, topic, environment or access_type is not the state's.
func lookupsDiffer(plan, state grantDecisionData) bool {
	return !plan.Application.Equal(state.Application) || !plan.Topic.Equal(state.Topic) ||
		!plan.Environment.Equal(state.Environment) || !plan.AccessType.Equal(state.AccessType)
}

// destroyReason is the reason sent when removing the block revokes the grant. The decision's own reason
// is added, not sent alone: it is allowed under APPROVED and may be left over from an earlier DENIED.
func destroyReason(d grantDecisionData) string {
	if reason := strings.TrimSpace(d.Reason.ValueString()); reason != "" {
		return destroyReasonPrefix + ": " + reason
	}
	return destroyReasonPrefix
}

const destroyReasonPrefix = "Decision removed from Terraform"

// approvalRevokeReason is the reason sent when removing an axual_application_access_grant_approval
// revokes the grant.
const approvalRevokeReason = "Revoked in terraform"

// removedByTerraform reports whether the grant's last close is the revoke of a removed decision block
// (destroyReason), so closed_outside_terraform doesn't report it. A user could type the same comment
// in the UI; the attribute only reports, so that is accepted. approvalRevokeReason doesn't count: it is
// on every grant revoked with the approval resource, mostly on purpose ("delete the approval to
// revoke"), and a decision written later should report it.
func removedByTerraform(g webclient.GrantView) bool {
	return g.Status == "Revoked" && strings.HasPrefix(g.Comment, destroyReasonPrefix)
}

// revokesOnDestroy reports whether removing the decision revokes its grant at apply. Delete revokes
// only an Approved grant; a Pending one can be approved by another block in the same apply first.
func revokesOnDestroy(d grantDecisionData) bool {
	status := d.CurrentStatus.ValueString()
	return d.RevokeOnDestroy.ValueBool() && known(d.GrantId) && (status == "Approved" || status == "Pending")
}

func (r *grantDecisionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var d grantDecisionData
	switch {
	case req.ID == "" && req.Identity != nil:
		var id grantDecisionIdentity
		resp.Diagnostics.Append(req.Identity.Get(ctx, &id)...)
		d.Topic, d.Environment, d.AccessType, d.Application = id.Topic, id.Environment, id.AccessType, id.Application
	case strings.Contains(req.ID, "/"):
		parts := strings.SplitN(req.ID, "/", 4)
		if len(parts) != 4 {
			resp.Diagnostics.AddError("Invalid import ID", "Use <topic>/<environment>/<access_type>/<application>, or a grant UID.")
			return
		}
		d.Topic, d.Environment, d.AccessType, d.Application = types.StringValue(parts[0]), types.StringValue(parts[1]),
			types.StringValue(strings.ToUpper(parts[2])), types.StringValue(parts[3])
	default:
		g, err := r.provider.client.GetGrantView(req.ID)
		if err != nil {
			resp.Diagnostics.AddError("Failed to read the application access grant", err.Error())
			return
		}
		d.Topic, d.Environment, d.AccessType = types.StringValue(g.TopicUid), types.StringValue(g.EnvironmentUid), types.StringValue(g.AccessType)
		d.Application = types.StringValue(firstNonEmptyString(g.ApplicationName, g.ApplicationUid))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	d.Id = types.StringValue(compositeDecisionID(d))
	d.RevokeOnDestroy = types.BoolValue(true)
	d.Decision, d.Reason = types.StringNull(), types.StringNull()
	d.GrantId, d.CurrentStatus = types.StringNull(), types.StringNull()
	d.ApplicationUid = types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, &d)...)
	r.setIdentity(ctx, d, resp.Identity, &resp.Diagnostics)
}

func (r *grantDecisionResource) setIdentity(ctx context.Context, d grantDecisionData, identity *tfsdk.ResourceIdentity, diags *diag.Diagnostics) {
	if identity == nil || diags.HasError() || !known(d.Id) {
		return
	}
	// The identity comes from id (MutableIdentity: it follows id to another grant).
	parts := strings.SplitN(d.Id.ValueString(), "/", 4)
	if len(parts) != 4 {
		return
	}
	diags.Append(identity.Set(ctx, grantDecisionIdentity{
		Topic: types.StringValue(parts[0]), Environment: types.StringValue(parts[1]),
		AccessType: types.StringValue(parts[2]), Application: types.StringValue(parts[3]),
	})...)
}

// compositeDecisionID is <topic>/<environment>/<access_type>/<application>. The application is
// last, so a name with a "/" still splits into four parts.
func compositeDecisionID(d grantDecisionData) string {
	return strings.Join([]string{d.Topic.ValueString(), d.Environment.ValueString(), d.AccessType.ValueString(), d.Application.ValueString()}, "/")
}

func unknownLookup(d grantDecisionData) bool {
	return d.Application.IsUnknown() || d.Topic.IsUnknown() || d.Environment.IsUnknown() || d.AccessType.IsUnknown()
}

func fillUnknown(v *types.String, value string) {
	if (v.IsUnknown() || v.IsNull()) && value != "" {
		*v = types.StringValue(value)
	}
}
