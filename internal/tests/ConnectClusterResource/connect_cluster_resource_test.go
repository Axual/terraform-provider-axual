package ConnectClusterResource

import (
	webclient "axual-webclient"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"testing"
	"time"

	. "axual.com/terraform-provider-axual/internal/tests"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/querycheck"
	"github.com/hashicorp/terraform-plugin-testing/querycheck/queryfilter"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const kc = "axual_connect_cluster.kc"

// secrets are never read back, so an import cannot fill them.
var secrets = []string{"vault.role_id", "vault.secret_id", "connect_api.password"}

func importID(byName bool) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[kc]
		if !ok {
			return "", fmt.Errorf("%s not in the state", kc)
		}
		last := rs.Primary.Attributes["id"]
		if byName {
			last = rs.Primary.Attributes["name"]
		}
		return rs.Primary.Attributes["instance_id"] + "/" + rs.Primary.Attributes["cluster_id"] + "/" + last, nil
	}
}

// checkPluginsRead waits until Platform Manager read the plugins of the registered cluster. It does that
// after the create, in the background.
func checkPluginsRead(s *terraform.State) error {
	return checkPluginsReadOf(kc)(s)
}

func checkPluginsReadOf(name string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		return pluginsRead(s.RootModule().Resources[name])
	}
}

func pluginsRead(rs *terraform.ResourceState) error {
	client, err := ApiClient()
	if err != nil {
		return err
	}
	path := fmt.Sprintf("instances/%s/clusters/%s/kafka-connects/%s/plugins",
		url.PathEscape(rs.Primary.Attributes["instance_id"]), url.PathEscape(rs.Primary.Attributes["cluster_id"]), url.PathEscape(rs.Primary.ID))
	for range 30 {
		// Platform Manager master sorts plugins only by class, type or version, not by the default "id".
		plugins, err := client.ListAll(path, url.Values{"sort": {"pluginClass,asc"}})
		if err != nil {
			return err
		}
		if len(plugins) > 0 {
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("Platform Manager read no plugins of %s in 60 seconds", rs.Primary.ID)
}

// checkRemoved proves the destroy removed the registration in Platform Manager.
func checkRemoved(s *terraform.State) error {
	client, err := ApiClient()
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "axual_connect_cluster" {
			continue
		}
		_, err := client.GetConnectCluster(rs.Primary.Attributes["instance_id"], rs.Primary.Attributes["cluster_id"], rs.Primary.ID)
		if err == nil {
			return fmt.Errorf("Kafka Connect cluster %s still exists", rs.Primary.ID)
		}
		if !errors.Is(err, webclient.NotFoundError) {
			return err
		}
	}
	return nil
}

func TestConnectClusterResource(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}
	SkipWithoutConnectClusterRegistration(t, config)
	provider := GetConnectRegisterProvider()

	// With a REST login in test_config.yaml every fixture registers with it (local.connect_api), and
	// a REST API with a login turns NO_AUTH away, so the switch to and from BASIC_AUTH is skipped.
	login := HasConnectApiLogin(config)
	skipWithLogin := func() (bool, error) { return login, nil }
	connectApiCheck := resource.ComposeTestCheckFunc(
		resource.TestCheckResourceAttr(kc, "connect_api.authentication", "NO_AUTH"),
		resource.TestCheckNoResourceAttr(kc, "connect_api.username"),
	)
	if login {
		connectApiCheck = resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr(kc, "connect_api.authentication", "BASIC_AUTH"),
			resource.TestCheckResourceAttr(kc, "connect_api.username", config.ConnectClusterApiUsername),
		)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,
		CheckDestroy:             checkRemoved,

		Steps: []resource.TestStep{
			{
				// The plan stops before Platform Manager is called.
				Config:      provider + GetFile("axual_connect_cluster_basic_auth_no_password.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile("Missing password"),
			},
			{
				// Platform Manager returns the Vault path without the "/", which would give an inconsistent result.
				Config:      provider + GetFile("axual_connect_cluster_vault_path_slash.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile("must not start or end with /"),
			},
			{
				// The test framework also checks that the next plan is empty.
				Config: provider + GetFile("axual_connect_cluster_initial.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet(kc, "id"),
					resource.TestCheckResourceAttr(kc, "name", "tf-test-kc-one"),
					resource.TestCheckResourceAttr(kc, "description", "Registered by the Terraform tests"),
					resource.TestCheckResourceAttr(kc, "auth_method", "MTLS"),
					resource.TestCheckResourceAttr(kc, "connect_url", config.ConnectClusterRegisterUrl),
					resource.TestCheckResourceAttr(kc, "authorized_group_ids.#", "1"),
					connectApiCheck,
					resource.TestCheckResourceAttr(kc, "vault.url", config.ConnectClusterVaultUrl),
					resource.TestCheckResourceAttr(kc, "vault.path", config.ConnectClusterVaultPath),
					resource.TestCheckResourceAttr(kc, "vault.approle_path", config.ConnectClusterVaultApprole),
					resource.TestCheckNoResourceAttr(kc, "log_viewer_url"),
					checkPluginsRead,
				),
			},
			{
				Config: provider + GetFile("axual_connect_cluster_updated.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(kc, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(kc, "description", "Changed by the Terraform tests"),
					resource.TestCheckResourceAttr(kc, "auth_method", "SASL_SCRAM"),
					resource.TestCheckResourceAttr(kc, "authorized_group_ids.#", "2"),
				),
			},
			{
				// A removed description, no authorized Groups and a new owner.
				Config: provider + GetFile("axual_connect_cluster_cleared.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(kc, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckNoResourceAttr(kc, "description"),
					resource.TestCheckResourceAttr(kc, "auth_method", "MTLS"),
					resource.TestCheckResourceAttr(kc, "authorized_group_ids.#", "0"),
					resource.TestCheckResourceAttrPair(kc, "owner_group_id", "axual_group.kc_deployers", "id"),
				),
			},
			{
				// The test worker has no REST login, so it accepts any user name and password.
				SkipFunc: skipWithLogin,
				Config:   provider + GetFile("axual_connect_cluster_basic_auth.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(kc, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(kc, "connect_api.authentication", "BASIC_AUTH"),
					resource.TestCheckResourceAttr(kc, "connect_api.username", "tf-test-user"),
				),
			},
			{
				// Without connect_api the default NO_AUTH applies again, and Platform Manager clears the user name.
				SkipFunc: skipWithLogin,
				Config:   provider + GetFile("axual_connect_cluster_cleared.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(kc, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(kc, "connect_api.authentication", "NO_AUTH"),
					resource.TestCheckNoResourceAttr(kc, "connect_api.username"),
				),
			},
			{
				ResourceName:            kc,
				ImportState:             true,
				ImportStateIdFunc:       importID(false),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: secrets,
				Config:                  provider + GetFile("axual_connect_cluster_cleared.tf"),
			},
			{
				ResourceName:            kc,
				ImportState:             true,
				ImportStateIdFunc:       importID(true),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: secrets,
				Config:                  provider + GetFile("axual_connect_cluster_cleared.tf"),
			},
			{
				// Platform Manager cannot rename, so the plan replaces the cluster.
				Config: provider + GetFile("axual_connect_cluster_renamed.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(kc, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(kc, "name", "tf-test-kc-renamed"),
			},
		},
	})
}

// TestConnectClusterQuery finds a registered Kafka Connect cluster with `terraform query`.
func TestConnectClusterQuery(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}
	SkipWithoutConnectClusterRegistration(t, config)
	provider := GetConnectRegisterProvider()

	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)},
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,
		CheckDestroy:             checkRemoved,

		Steps: []resource.TestStep{
			{
				Config: provider + GetFile("axual_connect_cluster_initial.tf"),
			},
			{
				// A query file has only list blocks.
				Query: true,
				Config: `
list "axual_connect_cluster" "kc" {
  provider         = axual
  include_resource = true
  config {
    name     = "tf-test-kc-one"
    instance = "` + config.ConnectClusterInstanceId + `"
  }
}
`,
				QueryResultChecks: []querycheck.QueryResultCheck{
					querycheck.ExpectLength("axual_connect_cluster.kc", 1),
					querycheck.ExpectResourceKnownValues("axual_connect_cluster.kc",
						queryfilter.ByDisplayName(knownvalue.StringExact("tf-test-kc-one")),
						[]querycheck.KnownValueCheck{
							{Path: tfjsonpath.New("auth_method"), KnownValue: knownvalue.StringExact("MTLS")},
							{Path: tfjsonpath.New("description"), KnownValue: knownvalue.StringExact("Registered by the Terraform tests")},
							{Path: tfjsonpath.New("cluster_id"), KnownValue: knownvalue.StringExact(config.ConnectClusterClusterId)},
						}),
				},
			},
		},
	})
}

// TestConnectClusterResourceBefore16 checks that the plan stops on a Platform Manager without Kafka
// Connect clusters. It runs only there.
func TestConnectClusterResourceBefore16(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				SkipFunc:    SkipStepFrom(16, 0, "axual_connect_cluster"),
				Config:      GetProvider() + GetFile("axual_connect_cluster_old_platform_manager.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`axual_connect_cluster needs Platform Manager 16\.0\.0 or later`),
			},
		},
	})
}

// TestConnectClusterWithConnector runs a KC+TLS connector on a Kafka Connect cluster that the same
// configuration registers. Platform Manager refuses to remove the Group of the running connector from
// authorized_group_ids, and the destroy removes the deployment before the Kafka Connect cluster.
func TestConnectClusterWithConnector(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}
	SkipWithoutConnectClusterRegistration(t, config)
	provider := GetConnectRegisterProvider()
	run := "axual_connect_cluster.run"
	state := "axual_application_deployment_state.kc_tls"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,
		CheckDestroy:             checkRemoved,

		Steps: []resource.TestStep{
			{
				// The plugins must be read before a deployment can name its target_version.
				Config: provider + GetFile("kc_run_cluster.tf"),
				Check:  checkPluginsReadOf(run),
			},
			{
				Config: provider + GetFile("kc_run_cluster.tf", "kc_run_connector.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.kc_tls", "target_id", run, "id"),
					resource.TestCheckResourceAttr(state, "current_state", "Running"),
				),
			},
			{
				Config:      provider + GetFile("kc_run_cluster_no_groups.tf", "kc_run_connector.tf"),
				ExpectError: regexp.MustCompile(`Not allowed to remove authorized Group\(s\) for which connectors\s+are\s+running`),
			},
		},
	})
}

// TestConnectClusterWithSaslConnector is TestConnectClusterWithConnector for SASL_SCRAM: it registers a
// SASL_SCRAM Kafka Connect cluster on the Connect workers at connectClusterSaslRegisterUrl, which log in to
// Kafka with SASL_SCRAM, and runs a KC+SASL connector on it.
func TestConnectClusterWithSaslConnector(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}
	SkipWithoutConnectClusterSaslRegistration(t, config)
	provider := GetConnectRegisterSaslProvider()
	run := "axual_connect_cluster.run"
	state := "axual_application_deployment_state.kc_sasl"
	authentication, username := "NO_AUTH", ""
	if HasConnectSaslApiLogin(config) {
		authentication, username = "BASIC_AUTH", config.ConnectClusterSaslApiUsername
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,
		CheckDestroy:             checkRemoved,

		Steps: []resource.TestStep{
			{
				// The plugins must be read before a deployment can name its target_version.
				Config: provider + GetFile("kc_run_sasl_cluster.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(run, "auth_method", "SASL_SCRAM"),
					resource.TestCheckResourceAttr(run, "connect_url", config.ConnectClusterSaslRegisterUrl),
					resource.TestCheckResourceAttr(run, "connect_api.authentication", authentication),
					checkUsername(run, username),
					resource.TestCheckResourceAttr(run, "vault.path", config.ConnectClusterSaslVaultPath),
					checkPluginsReadOf(run),
				),
			},
			{
				Config: provider + GetFile("kc_run_sasl_cluster.tf", "kc_run_sasl_connector.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_application_deployment.kc_sasl", "target_id", run, "id"),
					resource.TestCheckResourceAttrSet("axual_application_credential.kc_sasl", "id"),
					resource.TestCheckResourceAttr(state, "current_state", "Running"),
				),
			},
			{
				Config:      provider + GetFile("kc_run_sasl_cluster_no_groups.tf", "kc_run_sasl_connector.tf"),
				ExpectError: regexp.MustCompile(`Not allowed to remove authorized Group\(s\) for which connectors\s+are\s+running`),
			},
		},
	})
}

// checkUsername checks connect_api.username, or that there is none when username is empty.
func checkUsername(name, username string) resource.TestCheckFunc {
	if username == "" {
		return resource.TestCheckNoResourceAttr(name, "connect_api.username")
	}
	return resource.TestCheckResourceAttr(name, "connect_api.username", username)
}
