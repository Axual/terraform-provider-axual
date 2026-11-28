package provider

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
)

// changedKnown reports whether a planned value is known and differs from the state. A value that is
// known only after apply can stay the same, so it does not count as a change.
func changedKnown(planned, current attr.Value) bool {
	return !planned.IsUnknown() && !planned.Equal(current)
}

// warnChangeRefused adds a plan warning for a change that Platform Manager cannot make in place. The
// provider does not replace the object by itself, on purpose: a replacement deletes the object first,
// so the user must ask for it. object names the object, for example "an application credential";
// reason is an extra sentence, or empty.
func warnChangeRefused(diags *diag.Diagnostics, attribute, object, reason string) {
	// The provider cannot see -replace: Terraform calls ModifyPlan with the old state for a replacement too.
	detail := fmt.Sprintf("Platform Manager cannot change `%s` of %s in place. Unless this plan replaces it, the apply will fail.", attribute, object)
	if reason != "" {
		detail += " " + reason
	}
	detail += " To replace it, run terraform apply -replace=<resource address>, or remove its block, apply, and add it again."
	diags.AddAttributeWarning(path.Root(attribute), fmt.Sprintf("%s cannot be changed", attribute), detail)
}

// warnParentMayChange adds a plan warning when the id of a parent (for example the application of a
// credential) is known only after apply, usually because the parent is replaced. If the id then really
// changes, the update fails. The provider does not replace the object for an unknown id: the same id can
// also be unknown when a data source is read again at apply time, and a replacement would then delete it
// for nothing (a credential gets a new password, a topic config deletes the Kafka topic).
func warnParentMayChange(diags *diag.Diagnostics, attribute, object, parent string) {
	diags.AddAttributeWarning(path.Root(attribute), fmt.Sprintf("%s is known only after apply", attribute),
		fmt.Sprintf("If `%s` changes, for example because the %s is replaced, the apply fails: Platform Manager cannot "+
			"change it in place. When Platform Manager has deleted %s together with the old %s, the next apply creates it again. "+
			"If the value stays the same, the apply works.", attribute, parent, object, parent))
}
