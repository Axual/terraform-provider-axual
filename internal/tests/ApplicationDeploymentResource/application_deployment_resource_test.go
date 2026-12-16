package ApplicationDeploymentResource

import (
	"fmt"
	"regexp"
	"testing"

	. "axual.com/terraform-provider-axual/internal/tests"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// idUnchanged returns a check that fails if resourceName's id ever differs from the id captured
// the first time it runs. It proves an update was applied in place rather than by destroying and
// recreating the resource, which a plain attribute check cannot tell apart from a replace.
func idUnchanged(resourceName string, capturedId *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("no resource %q in state", resourceName)
		}
		if *capturedId == "" {
			*capturedId = rs.Primary.ID
			return nil
		}
		if rs.Primary.ID != *capturedId {
			return fmt.Errorf("resource %q was replaced: id changed from %q to %q", resourceName, *capturedId, rs.Primary.ID)
		}
		return nil
	}
}

// idReplaced returns a check that fails unless resourceName's id differs from capturedId, and then
// captures the new id, so later idUnchanged checks follow the replacement.
func idReplaced(resourceName string, capturedId *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("no resource %q in state", resourceName)
		}
		if rs.Primary.ID == *capturedId {
			return fmt.Errorf("resource %q was not replaced: id is still %q", resourceName, rs.Primary.ID)
		}
		*capturedId = rs.Primary.ID
		return nil
	}
}

func TestApplicationDeploymentResource(t *testing.T) {
	var deploymentId string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			// Test missing active Application Principal - should fail pre-flight check
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_setup.tf",
					"axual_application_deployment_no_active_principal.tf",
				),
				ExpectError: regexp.MustCompile(`No active Application Principal`),
			},
			// A config the connect plugin does not accept: the provider must report the API's own
			// message rather than swallow it.
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_setup.tf",
					"axual_application_deployment_invalid_config.tf",
				),
				ExpectError: regexp.MustCompile(`Invalid config uploaded`),
			},
			// A Connector deployment can be created with no `configs` at all: the API registers the
			// deployment target and takes the configs later, so the provider only warns that the
			// deployment cannot be started yet. The next step adds the configs to the same
			// deployment, in place.
			{
				SkipFunc: SkipStepBefore(16, 0, "Connector deployments without configs"),
				Config: GetProvider() + GetFile(
					"axual_application_deployment_setup.tf",
					"axual_application_deployment_missing_configs.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.connector_axual_application_deployment", "environment", "axual_environment.tf-test-env", "id"),
					resource.TestCheckNoResourceAttr("axual_application_deployment.connector_axual_application_deployment", "configs.%"),
					idUnchanged("axual_application_deployment.connector_axual_application_deployment", &deploymentId),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_setup.tf",
					"axual_application_deployment_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.connector_axual_application_deployment", "environment", "axual_environment.tf-test-env", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.connector_axual_application_deployment", "application", "axual_application.tf-test-app", "id"),
					resource.TestCheckResourceAttr("axual_application_deployment.connector_axual_application_deployment", "configs.topic", "test-topic"),
					resource.TestCheckResourceAttr("axual_application_deployment.connector_axual_application_deployment", "configs.tasks.max", "1"),
					CheckBodyMatchesFile("axual_application_principal.connector_axual_application_principal", "principal", CertPath("connector-cert.crt")),
					CheckBodyMatchesFile("axual_application_principal.connector_axual_application_principal", "private_key", CertPath("connector-cert.key")),
					idUnchanged("axual_application_deployment.connector_axual_application_deployment", &deploymentId),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_setup.tf",
					"axual_application_deployment_updated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.connector_axual_application_deployment", "environment", "axual_environment.tf-test-env", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.connector_axual_application_deployment", "application", "axual_application.tf-test-app", "id"),
					resource.TestCheckResourceAttr("axual_application_deployment.connector_axual_application_deployment", "configs.topic", "test-topic"),
					resource.TestCheckResourceAttr("axual_application_deployment.connector_axual_application_deployment", "configs.tasks.max", "2"),
					idUnchanged("axual_application_deployment.connector_axual_application_deployment", &deploymentId),
				),
			},
			{
				ResourceName:            "axual_application_deployment.connector_axual_application_deployment",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"access_grants"}, // not read back
				Config:                  GetProvider() + GetFile("axual_application_deployment_updated.tf"),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_setup.tf",
					"axual_application_deployment_cert_rotated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.connector_axual_application_deployment", "environment", "axual_environment.tf-test-env", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.connector_axual_application_deployment", "application", "axual_application.tf-test-app", "id"),
					CheckBodyMatchesFile("axual_application_principal.connector_axual_application_principal", "principal", CertPath("connector_cert_rotated.cer")),
					CheckBodyMatchesFile("axual_application_principal.connector_axual_application_principal", "private_key", CertPath("connector_cert_rotated.key")),
				),
			},
			// `configs = {}` removes all configs of the running connector. A Connector without configs
			// cannot be started, so the update leaves it stopped and only warns.
			{
				SkipFunc: SkipStepBefore(16, 0, "removing all configs with configs = {}"),
				Config: GetProvider() + GetFile(
					"axual_application_deployment_setup.tf",
					"axual_application_deployment_configs_removed.tf",
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("axual_application_deployment.connector_axual_application_deployment", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_application_deployment.connector_axual_application_deployment", "configs.%", "0"),
					idUnchanged("axual_application_deployment.connector_axual_application_deployment", &deploymentId),
				),
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetProvider() + GetFile(
					"axual_application_deployment_setup.tf",
					"axual_application_deployment_configs_removed.tf",
				),
			},
		},
	})
}

// KSML deployments on a Platform Manager without KSML runtimes: no target_id.
func TestApplicationDeploymentKSMLResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { SkipWithKsmlRuntimes(t) },
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			// Test invalid `restart_policy` - should fail validation
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_ksml_setup.tf",
					"axual_application_deployment_ksml_invalid_restart_policy.tf",
				),
				ExpectError: regexp.MustCompile(`Attribute restart_policy value must be one of: `),
			},
			// Test missing `definition` - should fail response
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_ksml_setup.tf",
					"axual_application_deployment_ksml_missing_definition.tf",
				),
				ExpectError: regexp.MustCompile(`KSML_DEFINITION must be provided`),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_ksml_setup.tf",
					"axual_application_deployment_ksml_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.ksml_axual_application_deployment", "environment", "axual_environment.tf-test-ksml-env", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.ksml_axual_application_deployment", "application", "axual_application.tf-test-ksml-app", "id"),
					resource.TestCheckResourceAttr("axual_application_deployment.ksml_axual_application_deployment", "type", "Ksml"),
					resource.TestCheckResourceAttr("axual_application_deployment.ksml_axual_application_deployment", "deployment_size", "S"),
					resource.TestCheckResourceAttr("axual_application_deployment.ksml_axual_application_deployment", "restart_policy", "on_exit"),
					resource.TestCheckResourceAttrSet("axual_application_deployment.ksml_axual_application_deployment", "definition"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_application_deployment_ksml_setup.tf",
					"axual_application_deployment_ksml_updated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.ksml_axual_application_deployment", "environment", "axual_environment.tf-test-ksml-env", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.ksml_axual_application_deployment", "application", "axual_application.tf-test-ksml-app", "id"),
					resource.TestCheckResourceAttr("axual_application_deployment.ksml_axual_application_deployment", "type", "Ksml"),
					resource.TestCheckResourceAttr("axual_application_deployment.ksml_axual_application_deployment", "deployment_size", "M"),
					resource.TestCheckNoResourceAttr("axual_application_deployment.ksml_axual_application_deployment", "restart_policy"),
					resource.TestCheckResourceAttrSet("axual_application_deployment.ksml_axual_application_deployment", "definition"),
				),
			},
			{
				ResourceName:            "axual_application_deployment.ksml_axual_application_deployment",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"access_grants"}, // not read back
				Config:                  GetProvider() + GetFile("axual_application_deployment_ksml_updated.tf"),
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetProvider() + GetFile(
					"axual_application_deployment_ksml_setup.tf",
					"axual_application_deployment_ksml_updated.tf",
				),
			},
		},
	})
}

// KSML deployments on an axual_ksml_runtime.
func TestApplicationDeploymentKSMLRuntimeResource(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}

	const deployment = "axual_application_deployment.ksml_axual_application_deployment"
	var deploymentId string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { SkipWithoutKsmlRuntime(t, config) },
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			// Test invalid `restart_policy` - should fail validation
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_invalid_restart_policy.tf",
				),
				ExpectError: regexp.MustCompile(`Attribute restart_policy value must be one of: `),
			},
			// Platform Manager refuses a new KSML deployment that names no KSML runtime.
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_no_target.tf",
				),
				ExpectError: regexp.MustCompile(`referring\s+to\s+a\s+KSML\s+runtime\s+must\s+be\s+provided`),
			},
			// The application's owner Group is not in the authorized Groups of the KSML runtime.
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_not_authorized.tf",
				),
				ExpectError: regexp.MustCompile(`is\s+not\s+authorized\s+to\s+deploy\s+to\s+KSML\s+runtime`),
			},
			// A KSML deployment on a KSML runtime can be created without `definition`; the next step adds it in place.
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_missing_definition.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(deployment, "target_id", "axual_ksml_runtime.tf_test_ksml_runtime", "id"),
					resource.TestCheckResourceAttr(deployment, "type", "Ksml"),
					resource.TestCheckNoResourceAttr(deployment, "definition"),
					idUnchanged(deployment, &deploymentId),
				),
			},
			// Still without `definition`, a change of `deployment_size` alone is an update in place that does
			// not try to start the deployment.
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_missing_definition_resized.tf",
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(deployment, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(deployment, "deployment_size", "L"),
					resource.TestCheckNoResourceAttr(deployment, "definition"),
					idUnchanged(deployment, &deploymentId),
				),
			},
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(deployment, "environment", "axual_environment.tf-test-ksml-env", "id"),
					resource.TestCheckResourceAttrPair(deployment, "application", "axual_application.tf-test-ksml-app", "id"),
					resource.TestCheckResourceAttrPair(deployment, "target_id", "axual_ksml_runtime.tf_test_ksml_runtime", "id"),
					resource.TestCheckResourceAttr(deployment, "type", "Ksml"),
					resource.TestCheckResourceAttr(deployment, "deployment_size", "S"),
					resource.TestCheckResourceAttr(deployment, "restart_policy", "on_exit"),
					resource.TestCheckResourceAttrSet(deployment, "definition"),
					idUnchanged(deployment, &deploymentId),
				),
			},
			{
				// A configuration without `target_id` keeps the KSML runtime the deployment has: this is
				// what a configuration written before Platform Manager had KSML runtimes looks like.
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_no_target.tf",
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(deployment, "target_id", "axual_ksml_runtime.tf_test_ksml_runtime", "id"),
					idUnchanged(deployment, &deploymentId),
				),
			},
			{
				// Another `target_id` replaces the started deployment: Platform Manager moves it only while undeployed.
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_moved.tf",
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(deployment, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(deployment, "target_id", "axual_ksml_runtime.tf_test_ksml_runtime_2", "id"),
					idReplaced(deployment, &deploymentId),
				),
			},
			{
				// Back on the first KSML runtime, again by a replacement. The second KSML runtime leaves the
				// configuration in the same apply: Terraform deletes the deployment before it.
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_moved_back.tf",
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(deployment, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction("axual_ksml_runtime.tf_test_ksml_runtime_2", plancheck.ResourceActionDestroy),
					},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(deployment, "target_id", "axual_ksml_runtime.tf_test_ksml_runtime", "id"),
					idReplaced(deployment, &deploymentId),
				),
			},
			{
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_updated.tf",
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(deployment, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(deployment, "environment", "axual_environment.tf-test-ksml-env", "id"),
					resource.TestCheckResourceAttrPair(deployment, "application", "axual_application.tf-test-ksml-app", "id"),
					resource.TestCheckResourceAttrPair(deployment, "target_id", "axual_ksml_runtime.tf_test_ksml_runtime", "id"),
					resource.TestCheckResourceAttr(deployment, "type", "Ksml"),
					resource.TestCheckResourceAttr(deployment, "deployment_size", "M"),
					resource.TestCheckNoResourceAttr(deployment, "restart_policy"),
					resource.TestCheckResourceAttrSet(deployment, "definition"),
					idUnchanged(deployment, &deploymentId),
				),
			},
			{
				ResourceName:      deployment,
				ImportState:       true,
				ImportStateVerify: true,
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_updated.tf",
				),
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetKsmlProvider() + GetFile(
					"axual_application_deployment_ksml_runtime_setup.tf",
					"axual_application_deployment_ksml_runtime_updated.tf",
				),
			},
		},
	})
}

// TestApplicationDeploymentFlinkManualTablesResource creates a FLINK_SQL deployment from scratch
// with `generate_tables_sql` left unset, i.e. with the `CREATE TEMPORARY TABLE` DDL written by hand.
// It needs the instance's resolved topic prefix, because the DDL names the real Kafka topic.
func TestApplicationDeploymentFlinkManualTablesResource(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}
	SkipWithoutVerverica(t, config)
	if config.ResolvedTopicPrefix == "" {
		SkipForMissingConfig(t, config, "resolvedTopicPrefix is not set in test_config.yaml, so the Kafka topic names in the hand-written DDL cannot be built")
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_manual_tables.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "type", "FLINK_SQL"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "deployment_size", "S"),
					// Unset in the configuration, so the API's own default comes back.
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "generate_tables_sql", "false"),
					resource.TestCheckResourceAttrSet("axual_application_deployment.flink_axual_application_deployment", "sql_script"),
				),
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_manual_tables.tf",
				),
			},
		},
	})
}

func TestApplicationDeploymentFlinkResource(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}
	SkipWithoutVerverica(t, config)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			// Test missing `sql_script` - should fail response
			{
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_missing_sql_script.tf",
				),
				ExpectError: regexp.MustCompile(`requires a .sql_script.`),
			},
			{
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.flink_axual_application_deployment", "environment", "axual_environment.tf-test-flink-env", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.flink_axual_application_deployment", "application", "axual_application.tf-test-flink-app", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.flink_axual_application_deployment", "target_id", "axual_flink_cluster.tf-test-flink-cluster", "id"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "type", "FLINK_SQL"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "deployment_size", "S"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "generate_tables_sql", "true"),
					resource.TestCheckResourceAttrSet("axual_application_deployment.flink_axual_application_deployment", "sql_script"),
				),
			},
			{
				// Update the SQL script only: stops the job, PATCHes the SQL and starts it again.
				// The size is unchanged so a failure here names the SQL.
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_updated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.flink_axual_application_deployment", "environment", "axual_environment.tf-test-flink-env", "id"),
					resource.TestCheckResourceAttrPair("axual_application_deployment.flink_axual_application_deployment", "application", "axual_application.tf-test-flink-app", "id"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "type", "FLINK_SQL"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "deployment_size", "S"),
					resource.TestCheckResourceAttrSet("axual_application_deployment.flink_axual_application_deployment", "sql_script"),
				),
			},
			{
				// Change the size only: the provider sends a `flink_task_size`-only patch, which the
				// API applies through `saveTaskSizeOnly` - no stop, no Ververica call, no restart.
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_resize.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "type", "FLINK_SQL"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "deployment_size", "M"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "generate_tables_sql", "true"),
					resource.TestCheckResourceAttrSet("axual_application_deployment.flink_axual_application_deployment", "sql_script"),
				),
			},
			{
				// A second update in a row: the deployment was stopped by the previous one, so the
				// API now offers `resume` instead of `start` (AXPD-11906).
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_updated_again.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "type", "FLINK_SQL"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "deployment_size", "M"),
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "generate_tables_sql", "true"),
				),
			},
			{
				// generate_tables_sql left out of the configuration: it is Optional and Computed, so
				// the value the API reports is kept and the plan stays empty.
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_generate_tables_unset.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_application_deployment.flink_axual_application_deployment", "generate_tables_sql", "true"),
				),
			},
			{
				ResourceName:            "axual_application_deployment.flink_axual_application_deployment",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"access_grants"}, // not read back
				Config:                  GetProvider() + GetFile("axual_application_deployment_flink_generate_tables_unset.tf"),
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetFlinkProvider() + GetFile(
					"axual_application_deployment_flink_setup.tf",
					"axual_application_deployment_flink_generate_tables_unset.tf",
				),
			},
		},
	})
}

// TestApplicationDeploymentImportNotFound covers importing a nonexistent deployment id - unlike
// the equivalent credential case, GetApplicationDeployment already answers a clean 404 that
// ImportState already translates into "Application Deployment Not Found". This locks that in.
func TestApplicationDeploymentImportNotFound(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,
		Steps: []resource.TestStep{
			{
				ResourceName:  "axual_application_deployment.import_target",
				ImportState:   true,
				ImportStateId: "00000000000000000000000000000000",
				Config:        GetProvider() + GetFile("axual_application_deployment_import_target.tf"),
				ExpectError:   regexp.MustCompile("Application Deployment Not Found"),
			},
		},
	})
}
