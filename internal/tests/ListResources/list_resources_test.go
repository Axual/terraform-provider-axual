package ListResources

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	. "axual.com/terraform-provider-axual/internal/tests"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/querycheck"
	"github.com/hashicorp/terraform-plugin-testing/querycheck/queryfilter"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// The list blocks below select only the resources created by list_resources_setup.tf, by
// environment, name, or schema.
const queryAll = `
list "axual_environment" "env" {
  provider         = axual
  include_resource = true
  config { name = "tf-query-env" }
}
list "axual_topic" "topic" {
  provider         = axual
  include_resource = true
  config { name = "tf-query-topic" }
}
list "axual_topic_config" "topic_config" {
  provider         = axual
  include_resource = true
  config { environment = "tfqueryenv" }
}
list "axual_topic_config" "topic_config_by_topic" {
  provider = axual
  config {
    topic       = "tf-query-topic"
    environment = "tfqueryenv"
  }
}
list "axual_application" "apps" {
  provider         = axual
  include_resource = true
  config { short_name = "tfquery" }
}
list "axual_application_credential" "credential" {
  provider         = axual
  include_resource = true
  config { environment = "tfqueryenv" }
}
list "axual_application_access_grant" "grants" {
  provider = axual
  config { environment = "tfqueryenv" }
}
list "axual_application_access_grant" "producer_grants" {
  provider = axual
  config {
    environment = "tfqueryenv"
    access_type = "PRODUCER"
  }
}
list "axual_application_access_grant_approval" "approval" {
  provider         = axual
  include_resource = true
  config { environment = "tfqueryenv" }
}
list "axual_application_access_grant_rejection" "rejection" {
  provider         = axual
  include_resource = true
  config { environment = "tfqueryenv" }
}
list "axual_application_access_grant_decision" "decision" {
  provider         = axual
  include_resource = true
  config { environment = "tfqueryenv" }
}
list "axual_application_deployment" "deployment" {
  provider         = axual
  include_resource = true
  config { environment = "tfqueryenv" }
}
list "axual_application_deployment_state" "deployment_state" {
  provider         = axual
  include_resource = true
  config { application = "tfqueryconnector" }
}
list "axual_schema_version" "schema" {
  provider         = axual
  include_resource = true
  config { schema = "io.axual.tfquery.Person" }
}
list "axual_schema_masked_fields" "masked" {
  provider         = axual
  include_resource = true
  config { schema = "io.axual.tfquery.Person" }
}
list "axual_application_principal" "principal" {
  provider         = axual
  include_resource = true
  config { environment = "tfqueryenv" }
}
list "axual_topic_browse_permissions" "browse" {
  provider         = axual
  include_resource = true
  config { environment = "tfqueryenv" }
}
`

// queryGroupAndUser lists the test group and user by name and e-mail.
const queryGroupAndUser = `
list "axual_group" "group" {
  provider         = axual
  include_resource = true
  config { name = "%s" }
}
list "axual_user" "user" {
  provider         = axual
  include_resource = true
  config { email = "%s" }
}
`

// queryByOwnerName checks that a group can be given by its name.
const queryByOwnerName = `
list "axual_topic" "owned" {
  provider = axual
  config {
    name   = "tf-query-topic"
    owners = "%s"
  }
}
`

// expectDisplayNamesEndWith fails when a result of the list has a display name without the suffix.
type expectDisplayNamesEndWith struct {
	address string
	suffix  string
}

func (e expectDisplayNamesEndWith) CheckQuery(_ context.Context, req querycheck.CheckQueryRequest, resp *querycheck.CheckQueryResponse) {
	for _, result := range req.Query {
		if strings.TrimPrefix(result.Address, "list.") == e.address && !strings.HasSuffix(result.DisplayName, e.suffix) {
			resp.Error = fmt.Errorf("%s - result %q does not end with %q", e.address, result.DisplayName, e.suffix)
			return
		}
	}
}

func TestListResources(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}
	setup := GetProvider() + GetFile("list_resources_setup.tf")

	resource.Test(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_14_0),
		},
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: setup,
			},
			{
				Query:  true,
				Config: queryAll,
				QueryResultChecks: []querycheck.QueryResultCheck{
					querycheck.ExpectLength("axual_environment.env", 1),
					querycheck.ExpectLength("axual_topic.topic", 1),
					// Connector logging, when on, adds a topic config for its logging topic.
					querycheck.ExpectLengthAtLeast("axual_topic_config.topic_config", 1),
					// A topic config display name is "<topic> on <environment short name>".
					expectDisplayNamesEndWith{address: "axual_topic_config.topic_config", suffix: " on tfqueryenv"},
					querycheck.ExpectLength("axual_topic_config.topic_config_by_topic", 1),
					querycheck.ExpectLengthAtLeast("axual_application.apps", 2),
					// The display name of an application is its name.
					querycheck.ExpectResourceKnownValues("axual_application.apps",
						queryfilter.ByDisplayName(knownvalue.StringExact("tf-query-connector")),
						[]querycheck.KnownValueCheck{{Path: tfjsonpath.New("name"), KnownValue: knownvalue.StringExact("tf-query-connector")}}),
					querycheck.ExpectLength("axual_application_principal.principal", 1),
					querycheck.ExpectLength("axual_topic_browse_permissions.browse", 1),
					querycheck.ExpectResourceKnownValues("axual_application_access_grant_rejection.rejection",
						queryfilter.ByDisplayName(knownvalue.StringRegexp(regexp.MustCompile("^tfquerycustom consumer"))),
						[]querycheck.KnownValueCheck{
							{Path: tfjsonpath.New("reason"), KnownValue: knownvalue.StringExact("Rejected by the terraform query tests")},
						}),
					querycheck.ExpectLength("axual_application_credential.credential", 1),
					querycheck.ExpectLength("axual_application_access_grant.grants", 2),
					querycheck.ExpectLength("axual_application_access_grant.producer_grants", 1),
					querycheck.ExpectLength("axual_application_access_grant_approval.approval", 1),
					querycheck.ExpectLength("axual_application_access_grant_rejection.rejection", 1),
					// One APPROVED (the producer grant) and one DENIED with the platform's comment (the consumer grant).
					querycheck.ExpectLength("axual_application_access_grant_decision.decision", 2),
					querycheck.ExpectResourceKnownValues("axual_application_access_grant_decision.decision",
						queryfilter.ByDisplayName(knownvalue.StringRegexp(regexp.MustCompile("^tfquerycustom consumer"))),
						[]querycheck.KnownValueCheck{
							{Path: tfjsonpath.New("decision"), KnownValue: knownvalue.StringExact("DENIED")},
							{Path: tfjsonpath.New("reason"), KnownValue: knownvalue.StringExact("Rejected by the terraform query tests")},
						}),
					querycheck.ExpectLength("axual_application_deployment.deployment", 1),
					querycheck.ExpectLength("axual_application_deployment_state.deployment_state", 1),
					querycheck.ExpectLength("axual_schema_version.schema", 1),
					querycheck.ExpectLength("axual_schema_masked_fields.masked", 1),
					querycheck.ExpectResourceKnownValues("axual_schema_masked_fields.masked",
						queryfilter.ByDisplayName(knownvalue.StringExact("io.axual.tfquery.Person")),
						[]querycheck.KnownValueCheck{
							{Path: tfjsonpath.New("fields").AtMapKey("name").AtMapKey("strict"), KnownValue: knownvalue.Bool(true)},
						}),

					// One result, so select it by identity and check its display name.
					querycheck.ExpectResourceDisplayName("axual_application_deployment.deployment",
						queryfilter.ByResourceIdentity(map[string]knownvalue.Check{"id": knownvalue.NotNull()}),
						knownvalue.StringExact("tfqueryconnector on tfqueryenv")),

					querycheck.ExpectResourceKnownValues("axual_topic.topic",
						queryfilter.ByDisplayName(knownvalue.StringExact("tf-query-topic")),
						[]querycheck.KnownValueCheck{
							{Path: tfjsonpath.New("key_type"), KnownValue: knownvalue.StringExact("String")},
							{Path: tfjsonpath.New("retention_policy"), KnownValue: knownvalue.StringExact("delete")},
							{Path: tfjsonpath.New("description"), KnownValue: knownvalue.StringExact("Topic for the terraform query tests")},
						}),
					querycheck.ExpectResourceKnownValues("axual_topic_config.topic_config",
						queryfilter.ByDisplayName(knownvalue.StringExact("tf-query-topic on tfqueryenv")),
						[]querycheck.KnownValueCheck{
							{Path: tfjsonpath.New("partitions"), KnownValue: knownvalue.Int64Exact(1)},
							{Path: tfjsonpath.New("retention_time"), KnownValue: knownvalue.Int64Exact(864000)},
						}),
					querycheck.ExpectResourceKnownValues("axual_application.apps",
						queryfilter.ByDisplayName(knownvalue.StringExact("tf-query-custom")),
						[]querycheck.KnownValueCheck{
							{Path: tfjsonpath.New("application_type"), KnownValue: knownvalue.StringExact("Custom")},
							{Path: tfjsonpath.New("short_name"), KnownValue: knownvalue.StringExact("tfquerycustom")},
						}),
					querycheck.ExpectResourceKnownValues("axual_application_deployment.deployment",
						queryfilter.ByDisplayName(knownvalue.StringExact("tfqueryconnector on tfqueryenv")),
						[]querycheck.KnownValueCheck{
							// Exported with autostart = false, so a deployment state decides whether it runs.
							{Path: tfjsonpath.New("autostart"), KnownValue: knownvalue.Bool(false)},
							{Path: tfjsonpath.New("configs").AtMapKey("logger.name"), KnownValue: knownvalue.StringExact("tfquerylogger")},
						}),
				},
			},
			{
				Query:  true,
				Config: fmt.Sprintf(queryByOwnerName, config.GroupName),
				QueryResultChecks: []querycheck.QueryResultCheck{
					querycheck.ExpectLength("axual_topic.owned", 1),
				},
			},
			{
				Query:  true,
				Config: fmt.Sprintf(queryGroupAndUser, config.GroupName, config.UserEmail),
				QueryResultChecks: []querycheck.QueryResultCheck{
					// The display name of a group is its name.
					querycheck.ExpectResourceKnownValues("axual_group.group",
						queryfilter.ByDisplayName(knownvalue.StringExact(config.GroupName)),
						[]querycheck.KnownValueCheck{{Path: tfjsonpath.New("name"), KnownValue: knownvalue.StringExact(config.GroupName)}}),
					querycheck.ExpectLength("axual_user.user", 1),
				},
			},
			{
				Query: true,
				Config: `
list "axual_topic_config" "missing" {
  provider = axual
  config { environment = "tf-query-no-such-env" }
}
`,
				ExpectError: regexp.MustCompile(`no environment "tf-query-no-such-env" found`),
			},
			{
				// Import with an `identity` instead of an ID, for resources with an "id" identity and one
				// with a different identity attribute.
				Config:          setup,
				ResourceName:    "axual_topic.tf-query-topic",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				Config:          setup,
				ResourceName:    "axual_application.tf-query-custom",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				Config:          setup,
				ResourceName:    "axual_topic_config.tf-query-topic-config",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				Config:          setup,
				ResourceName:    "axual_application_access_grant_approval.tf-query-producer-approval",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				Config:          setup,
				ResourceName:    "axual_application_access_grant_rejection.tf-query-consumer-rejection",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				Config:          setup,
				ResourceName:    "axual_topic_browse_permissions.tf-query-browse",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				Config:          setup,
				ResourceName:    "axual_schema_masked_fields.tf-query-masked",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				// The same schema with other whitespace, as -generate-config-out writes it: stored without
				// an error, and the next plan is empty.
				Config: strings.Replace(setup, "tf_query_person.avsc", "tf_query_person_compact.avsc", 1),
			},
			{
				Destroy: true,
				Config:  setup,
			},
		},
	})
}
