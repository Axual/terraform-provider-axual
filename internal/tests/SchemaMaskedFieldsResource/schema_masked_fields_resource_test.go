package SchemaMaskedFieldsResource

import (
	"fmt"
	"regexp"
	"testing"

	. "axual.com/terraform-provider-axual/internal/tests"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const masked = "axual_schema_masked_fields.test"

func TestSchemaMaskedFieldsResource(t *testing.T) {
	var schemaID string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetProvider() + GetFile("axual_schema_masked_fields_initial.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(masked, "schema", "axual_schema_version.masking_v1", "schema_id"),
					resource.TestCheckResourceAttr(masked, "fields.%", "2"),
					resource.TestCheckResourceAttr(masked, "fields.email.strict", "true"),
					resource.TestCheckResourceAttr(masked, "fields.address.zip.strict", "false"),
					CheckSchemaMaskedFields(masked, "schema", "email:strict", "address.zip"),
				),
			},
			{
				// "phone" is only in version 2: a field of any version of the schema can be masked.
				Config: GetProvider() + GetFile("axual_schema_masked_fields_updated.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(masked, "fields.%", "2"),
					resource.TestCheckResourceAttr(masked, "fields.email.strict", "false"),
					resource.TestCheckResourceAttr(masked, "fields.phone.strict", "true"),
					CheckSchemaMaskedFields(masked, "schema", "email", "phone:strict"),
					func(s *terraform.State) error {
						schemaID = s.RootModule().Resources[masked].Primary.Attributes["schema"]
						return nil
					},
				),
			},
			{
				// A change in Self-Service, which this step must undo.
				PreConfig: func() {
					if err := MaskSchemaFields(schemaID, "id:strict"); err != nil {
						t.Fatalf("masking a field outside Terraform: %v", err)
					}
				},
				Config: GetProvider() + GetFile("axual_schema_masked_fields_updated.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(masked, "fields.%", "2"),
					CheckSchemaMaskedFields(masked, "schema", "email", "phone:strict"),
				),
			},
			{
				ResourceName:                         masked,
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "schema",
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources[masked]
					if !ok {
						return "", fmt.Errorf("%s is not in the state", masked)
					}
					return rs.Primary.Attributes["schema"], nil
				},
			},
			{
				Config: GetProvider() + GetFile("axual_schema_masked_fields_empty.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(masked, "fields.%", "0"),
					CheckSchemaMaskedFields(masked, "schema"),
				),
			},
			{
				// A nested field is named with a dot, like "address.zip"; "address" alone is not a field. The plan fails.
				Config:      GetProvider() + GetFile("axual_schema_masked_fields_unknown_field.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`"address" is not a field of any version of the schema`),
			},
			{
				Config: GetProvider() + GetFile("axual_schema_masked_fields_initial.tf"),
				Check:  CheckSchemaMaskedFields(masked, "schema", "email:strict", "address.zip"),
			},
			{
				// Removing the resource unmasks all fields of the schema.
				Config: GetProvider() + GetFile("axual_schema_versions.tf"),
				Check:  CheckSchemaMaskedFields("axual_schema_version.masking_v1", "schema_id"),
			},
			{
				Config:  GetProvider() + GetFile("axual_schema_versions.tf"),
				Destroy: true,
			},
		},
	})
}
