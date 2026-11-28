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
	detail := fmt.Sprintf("Platform Manager cannot change `%s` of %s, so this apply will fail.", attribute, object)
	if reason != "" {
		detail += " " + reason
	}
	detail += " To replace it, delete it first: remove its block and apply, then add it again. " +
		"Or replace it on purpose with terraform apply -replace=<resource address>."
	diags.AddAttributeWarning(path.Root(attribute), fmt.Sprintf("%s cannot be changed", attribute), detail)
}
