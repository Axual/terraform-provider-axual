package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Link attributes (topic_config, application_principal, application_credential, application_deployment,
// access_grants) only order resources in Terraform: they are not sent to Platform Manager and not read
// back. The provider checks that a link points at a resource of the same application, topic and
// environment: in the plan when the values are known, else at apply.

const linkImportNote = " Not sent to the platform and not read back, so it is null after an import."

func linkAttribute(desc string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: desc + linkImportNote, Optional: true}
}

// linkToCheck is the link value to check: known and changed (always on create, where state is null).
func linkToCheck(plan, state types.String) (string, bool) {
	if plan.IsNull() || plan.IsUnknown() || plan.ValueString() == "" || plan.Equal(state) {
		return "", false
	}
	return plan.ValueString(), true
}

// ownersKnown: all owner values are known, so the links can be checked in the plan. Links that are
// unknown in the plan are checked at apply.
func ownersKnown(vals ...types.String) bool {
	for _, v := range vals {
		if !known(v) {
			return false
		}
	}
	return true
}

// linkReadError reports a link that can't be read: gone, or another error.
func linkReadError(at path.Path, kind, id string, err error, diags *diag.Diagnostics) {
	if isGone(err) {
		diags.AddAttributeError(at, fmt.Sprintf("%s not found", kind),
			fmt.Sprintf("No %s %s that this user can see. Check the reference.", strings.ToLower(kind), id))
		return
	}
	diags.AddAttributeError(at, fmt.Sprintf("Failed to read the %s", strings.ToLower(kind)),
		fmt.Sprintf("Reading %s %s to check the link failed: %s", strings.ToLower(kind), id, err))
}

// checkTopicConfigLink checks that topic config id is the config of topic in environment.
func checkTopicConfigLink(p AxualProvider, at path.Path, id, topic, environment string, diags *diag.Diagnostics) {
	tc, err := p.client.ReadTopicConfigOnly(id)
	if err != nil {
		linkReadError(at, "Topic config", id, err, diags)
		return
	}
	if tc.Embedded.Stream.Uid != topic || tc.Embedded.Environment.Uid != environment {
		diags.AddAttributeError(at, "The topic config is for another topic or environment",
			fmt.Sprintf("Topic config %s is for topic %s in environment %s, but this resource is for topic %s in environment %s. "+
				"Reference the topic config of the same topic and environment.",
				id, tc.Embedded.Stream.Uid, tc.Embedded.Environment.Uid, topic, environment))
	}
}

// checkPrincipalLink checks that principal id belongs to application in environment.
func checkPrincipalLink(p AxualProvider, at path.Path, id, application, environment string, diags *diag.Diagnostics) {
	pr, err := p.client.ReadApplicationPrincipal(id)
	if err != nil {
		linkReadError(at, "Application principal", id, err, diags)
		return
	}
	checkOwner(at, "Application principal", id, pr.Embedded.Application.Uid, pr.Embedded.Environment.Uid, application, environment, diags)
}

// checkCredentialLink checks that credential id belongs to application in environment.
func checkCredentialLink(p AxualProvider, at path.Path, id, application, environment string, diags *diag.Diagnostics) {
	c, err := p.client.ReadApplicationCredential(id)
	if err != nil {
		linkReadError(at, "Application credential", id, err, diags)
		return
	}
	checkOwner(at, "Application credential", id, c.Application.ID, c.Environment.ID, application, environment, diags)
}

// checkDeploymentLink checks that deployment id belongs to application in environment.
func checkDeploymentLink(p AxualProvider, at path.Path, id, application, environment string, diags *diag.Diagnostics) {
	d, err := p.client.GetApplicationDeployment(id)
	if err != nil {
		linkReadError(at, "Application deployment", id, err, diags)
		return
	}
	checkOwner(at, "Application deployment", id, d.Embedded.Application.Uid, d.Embedded.Environment.Uid, application, environment, diags)
}

func checkOwner(at path.Path, kind, id, gotApp, gotEnv, application, environment string, diags *diag.Diagnostics) {
	if gotApp != application || gotEnv != environment {
		diags.AddAttributeError(at, fmt.Sprintf("The %s is for another application or environment", strings.ToLower(kind)),
			fmt.Sprintf("%s %s is for application %s in environment %s, but this resource is for application %s in environment %s. "+
				"Reference the %s of the same application and environment.",
				kind, id, gotApp, gotEnv, application, environment, strings.ToLower(kind)))
	}
}

// grantIDs returns the known, non-empty elements of access_grants. An unknown set gives nil.
func grantIDs(ctx context.Context, set types.Set, diags *diag.Diagnostics) []string {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}
	var elems []types.String
	diags.Append(set.ElementsAs(ctx, &elems, false)...)
	var ids []string
	for _, e := range elems {
		if !e.IsNull() && !e.IsUnknown() && e.ValueString() != "" {
			ids = append(ids, e.ValueString())
		}
	}
	return ids
}

// checkAccessGrants reads each grant in access_grants and checks that it is a grant of application in
// environment. With mustBeApproved (before a start), each grant must also be Approved.
func checkAccessGrants(ctx context.Context, p AxualProvider, at path.Path, set types.Set, application, environment string, mustBeApproved bool, diags *diag.Diagnostics) {
	for _, id := range grantIDs(ctx, set, diags) {
		g, err := p.client.GetGrantView(id)
		if err != nil {
			linkReadError(at, "Application access grant", id, err, diags)
			continue
		}
		if g.ApplicationUid != application || g.EnvironmentUid != environment {
			diags.AddAttributeError(at, "The access grant is for another application or environment",
				fmt.Sprintf("Application access grant %s is for application %s in environment %s, but this deployment is for application %s in environment %s. "+
					"Reference the grants of the same application and environment.", id, g.ApplicationUid, g.EnvironmentUid, application, environment))
			continue
		}
		if mustBeApproved && g.Status != "Approved" {
			diags.AddAttributeError(at, fmt.Sprintf("Access grant %s is %s, not Approved", grantName(*g), g.Status),
				fmt.Sprintf("The deployment can't start before its access grant %s is Approved; it is %s. Nothing was started. "+
					"Reference axual_application_access_grant_decision.<name>.grant_id in access_grants, so Terraform approves the grant first. "+
					"A grant id from axual_application_access_grant.<name>.id doesn't wait for the approval.", id, g.Status))
		}
	}
}

// accessGrantsChanged: the plan's access_grants is known and not the state's.
func accessGrantsChanged(plan, state types.Set) bool {
	return !plan.IsNull() && !plan.IsUnknown() && !plan.Equal(state)
}

// orderingHints maps a stable part of a Platform Manager answer that means "wrong order" to the link
// attribute that gives Terraform the order.
var orderingHints = []struct{ match, hint string }{
	{"Please provide authentication information for the application before requesting access",
		"Set application_principal or application_credential on the axual_application_access_grant, so Terraform creates the principal or credential first."},
	{"Cannot delete the last principal with active grants",
		"Set application_principal on the axual_application_access_grant that uses this principal, so Terraform removes the grant first."},
	{"Applications are actively mapped to streams",
		"Set topic_config on the axual_application_access_grant or axual_application_access_grant_decision of this topic, so Terraform removes the grant first."},
	{"Select a target Kafka Connect cluster first",
		"Set application_deployment on the axual_application_credential, so Terraform creates the deployment first."},
	{"cannot be deleted while the connector deployment is running",
		"Set access_grants on the axual_application_deployment (autostart) or the axual_application_deployment_state, and application_credential or application_principal on the grant, so Terraform stops the deployment first."},
	{"Application is currently deployed and can not be updated or deleted",
		"Set access_grants on the axual_application_deployment (autostart) or the axual_application_deployment_state, and application_credential or application_principal on the grant, so Terraform stops the deployment first."},
	{"does not have approved access on any stream",
		"Set access_grants = [axual_application_access_grant_decision.<name>.grant_id] on the deployment or the deployment state, so Terraform approves the grant first."},
	{"Please first create and approve Application Access Grant",
		"Set access_grants = [axual_application_access_grant_decision.<name>.grant_id] on the deployment or the deployment state, so Terraform approves the grant first."},
	{"Please first create an Application Principal or Application Credential",
		"Set access_grants = [axual_application_access_grant_decision.<name>.grant_id] on the deployment, and application_principal or application_credential on the grant, so Terraform creates the principal or credential first."},
	{"Private key not found in Vault",
		"Set application_deployment on the axual_application_principal, so Terraform creates the deployment first."},
	{"No active Application Principal",
		"Set access_grants = [axual_application_access_grant_decision.<name>.grant_id] on the deployment or the deployment state, and application_principal on the grant, so Terraform creates the principal and approves the grant first."},
}

// withOrderingHint returns msg with one sentence added that names the link attribute, when msg is a
// known Platform Manager answer about the order of resources. Other messages are returned as they are.
func withOrderingHint(msg string) string {
	for _, h := range orderingHints {
		if strings.Contains(msg, h.match) {
			return msg + "\n\n" + h.hint
		}
	}
	return msg
}

// withOrderingHints adds the ordering hint to each error in diags.
func withOrderingHints(diags diag.Diagnostics) diag.Diagnostics {
	var out diag.Diagnostics
	for _, d := range diags {
		if d.Severity() == diag.SeverityError {
			out.AddError(d.Summary(), withOrderingHint(d.Detail()))
		} else {
			out.Append(d)
		}
	}
	return out
}
