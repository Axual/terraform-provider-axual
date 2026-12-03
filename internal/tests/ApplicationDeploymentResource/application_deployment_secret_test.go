package ApplicationDeploymentResource

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"testing"

	. "axual.com/terraform-provider-axual/internal/tests"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const secretDeployment = "axual_application_deployment.secret"

// secretValues are every value the test sends in secret_configs_wo. None may reach the state or the log.
var secretValues = []string{"tf-acc-secret-one-7f3a", "tf-acc-secret-two-91c4", "tf-acc-secret-three-b20e"}

// providerLog captures what the in-process provider writes with the standard log package (the HTTP
// client logs there), so the check below can search it.
var providerLog bytes.Buffer

// secretsNotInState fails when a secret value is in any attribute of any resource in the state, in the
// captured provider log, or in the log files named by TF_LOG_PATH and TF_ACC_LOG_PATH (run with
// TF_LOG=DEBUG).
func secretsNotInState(values ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if err := valuesNotInState(values...)(s); err != nil {
			return err
		}
		logs := map[string]string{"the captured provider log": providerLog.String()}
		for _, name := range []string{"TF_LOG_PATH", "TF_ACC_LOG_PATH"} {
			if logPath := os.Getenv(name); logPath != "" {
				content, err := os.ReadFile(logPath)
				if err != nil {
					return fmt.Errorf("reading %s %s: %w", name, logPath, err)
				}
				logs[logPath] = withoutTestConfiguration(string(content))
			}
		}
		for source, content := range logs {
			for _, secret := range values {
				if line := lineContaining(content, secret); line > 0 {
					return fmt.Errorf("secret value found in %s, line %d (secret replaced by <secret>):\n%s",
						source, line, strings.ReplaceAll(logEntryAt(content, line), secret, "<secret>"))
				}
			}
		}
		return nil
	}
}

// valuesNotInState fails when a value is in any attribute of any resource in the state.
func valuesNotInState(values ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			for attribute, value := range rs.Primary.Attributes {
				for _, secret := range values {
					if strings.Contains(value, secret) {
						return fmt.Errorf("secret value found in the state: %s.%s", name, attribute)
					}
				}
			}
		}
		return nil
	}
}

// testConfigurationField is the field terraform-plugin-testing logs the step's configuration in, at
// TRACE ("Setting Terraform configuration"). The configuration holds the secrets as written, so
// that dump is not a leak.
const testConfigurationField = "test_terraform_configuration="

// withoutTestConfiguration blanks the multi-line test_terraform_configuration values in a log, and
// nothing else: hclog writes such a value on the lines after the key, each starting with "  | ". The
// lines are kept as empty lines, so a line number still points at the same line of the file.
func withoutTestConfiguration(content string) string {
	lines := strings.Split(content, "\n")
	inConfiguration := false
	for i, line := range lines {
		switch {
		case inConfiguration && strings.HasPrefix(line, "  | "):
			lines[i] = ""
		case strings.HasSuffix(strings.TrimRight(line, " \r"), testConfigurationField):
			inConfiguration = true
		default:
			inConfiguration = false
		}
	}
	return strings.Join(lines, "\n")
}

// logEntryAt returns the log entry around 1-based line n: the last line before it that starts an entry
// (not indented), up to line n, so a failure shows which logger wrote the line.
func logEntryAt(content string, n int) string {
	lines := strings.Split(content, "\n")
	start := n - 1
	for start > 0 && strings.HasPrefix(lines[start], " ") {
		start--
	}
	if n-start > 20 {
		return lines[start] + "\n  ...\n" + lines[n-1]
	}
	return strings.Join(lines[start:n], "\n")
}

// lineContaining returns the 1-based number of the first line of content that holds value, or 0.
func lineContaining(content, value string) int {
	index := strings.Index(content, value)
	if index < 0 {
		return 0
	}
	return strings.Count(content[:index], "\n") + 1
}

// TestApplicationDeploymentSecretConfigs covers secret_configs_wo on a Kafka Connect cluster: every
// apply is followed by the framework's empty-plan check, so a `*****` read back never shows a diff.
func TestApplicationDeploymentSecretConfigs(t *testing.T) {
	config, err := LoadProviderConfig()
	if err != nil {
		t.Fatalf("Error loading provider config: %v", err)
	}
	SkipWithoutConnectCluster(t, config)
	files := func(step string) string {
		return GetConnectProvider() + GetFile("secret_setup.tf", step)
	}
	var deploymentId string
	providerLog.Reset()
	log.SetOutput(io.MultiWriter(os.Stderr, &providerLog))
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		if providerLog.Len() == 0 {
			t.Log("WARNING: nothing was captured from the provider's standard log, so the log check proved nothing for it")
		}
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,
		// Write-only attributes need Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{
				// Platform Manager before 17.0.0 ignores secretConfigKeys and would store the secret as a
				// plain config: the plan stops.
				SkipFunc:    SkipStepFrom(16, 1, "secret_configs_wo"),
				Config:      files("secret_create.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`needs Platform Manager 17\.0\.0 or later`),
			},
			{
				// Scenarios 2 and 3: the secret is sent and stored, but kept out of configs and the state.
				SkipFunc: SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:   files("secret_create.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(secretDeployment, "secret_config_keys.#", "1"),
					resource.TestCheckTypeSetElemAttr(secretDeployment, "secret_config_keys.*", "tf.test.api.token"),
					resource.TestCheckNoResourceAttr(secretDeployment, "configs.tf.test.api.token"),
					resource.TestCheckNoResourceAttr(secretDeployment, "secret_configs_wo.%"),
					resource.TestCheckResourceAttr(secretDeployment, "configs.topics", "tf-ad-secret-topic"),
					idUnchanged(secretDeployment, &deploymentId),
					secretsNotInState(secretValues...),
				),
			},
			{
				// Scenario 4: a plain change only; the stored secret is kept.
				SkipFunc: SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:   files("secret_plain_change.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(secretDeployment, "configs.errors.tolerance", "none"),
					resource.TestCheckResourceAttr(secretDeployment, "secret_config_keys.#", "1"),
					idUnchanged(secretDeployment, &deploymentId),
				),
			},
			{
				// Scenario 4: a bumped version is an in-place update. The unit test
				// TestUpdateRequestMasksStoredSecrets checks that the new value is sent.
				SkipFunc: SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:   files("secret_bump.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(secretDeployment, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(secretDeployment, "secret_configs_wo_version", "2"),
					idUnchanged(secretDeployment, &deploymentId),
					secretsNotInState(secretValues...),
				),
			},
			{
				// A new key without a version bump shows a diff and is sent with its value.
				SkipFunc: SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:   files("secret_add_key.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(secretDeployment, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(secretDeployment, "secret_config_keys.#", "2"),
					resource.TestCheckTypeSetElemAttr(secretDeployment, "secret_config_keys.*", "tf.test.api.key"),
					secretsNotInState(secretValues...),
				),
			},
			{
				// Scenario 5, import: secrets stay out of configs. The version is not stored on the platform.
				SkipFunc:                SkipStepBefore(16, 1, "secret_configs_wo"),
				ResourceName:            secretDeployment,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"autostart", "secret_configs_wo_version"},
				Config:                  files("secret_add_key.tf"),
			},
			{
				// Adopting the deployment without its secrets: the plan warns, and the apply stops before
				// any request instead of deleting them.
				SkipFunc:    SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:      files("secret_missing.tf"),
				ExpectError: regexp.MustCompile(`Missing secret_configs_wo`),
			},
			{
				// The refused apply kept the state: the configuration with the secrets plans no change.
				SkipFunc: SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:   files("secret_add_key.tf"),
				PlanOnly: true,
			},
			{
				// Scenario 11: a key in both maps fails at plan time, naming it.
				SkipFunc:    SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:      files("secret_both_maps.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`"tf\.test\.api\.token" is set in both`),
			},
			{
				// Scenario 12: a key Platform Manager refuses as a secret fails the plan, naming the key,
				// so nothing is stopped or sent.
				SkipFunc:    SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:      files("secret_refused_key.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`"topics" in .secret_configs_wo. cannot be a secret`),
			},
			{
				// Scenarios 8 and 9: api.key is removed and deleted; api.token moves back to a plain value.
				SkipFunc: SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:   files("secret_back_to_plain.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(secretDeployment, "secret_config_keys.#", "0"),
					resource.TestCheckResourceAttr(secretDeployment, "configs.tf.test.api.token", "tf-acc-plain-token"),
					resource.TestCheckNoResourceAttr(secretDeployment, "configs.tf.test.api.key"),
					idUnchanged(secretDeployment, &deploymentId),
				),
			},
			{
				// Scenario 10: the plain value moves to secret_configs_wo and leaves the state.
				SkipFunc: SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:   files("secret_plain_to_secret.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(secretDeployment, "secret_config_keys.#", "1"),
					resource.TestCheckNoResourceAttr(secretDeployment, "configs.tf.test.api.token"),
					secretsNotInState(secretValues...),
					// The old value was a plain config in the step before, so plans and logs showed it
					// then; only the state must lose it.
					valuesNotInState("tf-acc-plain-token"),
					idUnchanged(secretDeployment, &deploymentId),
				),
			},
			{
				// terraform destroy works under a configuration without the secrets: the plan before
				// the destroy only warns.
				SkipFunc: SkipStepBefore(16, 1, "secret_configs_wo"),
				Config:   files("secret_missing.tf"),
				Destroy:  true,
			},
		},
	})
}
