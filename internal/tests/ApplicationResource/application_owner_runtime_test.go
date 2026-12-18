package ApplicationResource

import (
	"regexp"
	"testing"

	. "axual.com/terraform-provider-axual/internal/tests"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestApplicationOwnerChangeKSMLRuntime changes the owner of an application that has a deployment on a KSML
// runtime. From Platform Manager 17.0.0 (master builds report 16.1), the change is refused while the runtime does not
// authorize the new owner Group. One apply that authorizes the Group and changes the owner works, because the
// application has depends_on on the runtime.
func TestApplicationOwnerChangeKSMLRuntime(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}

	const application = "axual_application.tf_test_owner_change_app"
	const runtime = "axual_ksml_runtime.tf_test_owner_change_runtime"
	const newOwner = "axual_group.tf_test_owner_change_group"

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			SkipWithoutKsmlRuntime(t, config)
			SkipBefore(t, 16, 1, "the check of a new application owner against the authorized Groups of its runtimes")
		},
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_owner_runtime_setup.tf",
					"axual_application_owner_runtime_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(application, "owners", "data.axual_group.test_group", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.tf_test_owner_change_deployment", "target_id", runtime, "id"),
				),
			},
			// The KSML runtime of the deployment does not authorize the new owner Group.
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_owner_runtime_setup.tf",
					"axual_application_owner_runtime_refused.tf",
				),
				ExpectError: regexp.MustCompile(`is\s+not\s+authorized\s+on\s+the\s+runtimes\s+these\s+deployments\s+use`),
			},
			// The same apply authorizes the new owner Group on the KSML runtime, before it changes the owner.
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_owner_runtime_setup.tf",
					"axual_application_owner_runtime_authorized.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(application, "owners", newOwner, "id"),
					resource.TestCheckTypeSetElemAttrPair(runtime, "authorized_groups.*", newOwner, "id"),
				),
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetKsmlProvider() + GetFile(
					"axual_application_owner_runtime_setup.tf",
					"axual_application_owner_runtime_authorized.tf",
				),
			},
		},
	})
}
