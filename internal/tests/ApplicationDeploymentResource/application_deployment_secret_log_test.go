package ApplicationDeploymentResource

import "testing"

// TestWithoutTestConfiguration checks that the log check ignores only terraform-plugin-testing's dump
// of the step configuration, and still finds a secret anywhere else, multi-line fields included.
func TestWithoutTestConfiguration(t *testing.T) {
	const secret = "tf-acc-secret-one-7f3a"
	log := "2026-12-01T16:37:34.615+0100 [TRACE] sdk.helper_resource: Setting Terraform configuration: test_step_number=1\n" +
		"  test_terraform_configuration=\n" +
		"  | resource \"axual_application_deployment\" \"secret\" {\n" +
		"  |   secret_configs_wo = { \"tf.test.api.token\" = \"" + secret + "\" }\n" +
		"  | }\n" +
		"2026-12-01T16:37:35.000+0100 [DEBUG] provider: request sent\n"

	if line := lineContaining(withoutTestConfiguration(log), secret); line != 0 {
		t.Errorf("the configuration dump counts as a leak, line %d", line)
	}

	leaks := []struct {
		name    string
		content string
		line    int
	}{
		{"a plain log line", log + "2026-12-01T16:37:36.000+0100 [DEBUG] provider: body " + secret + "\n", 7},
		{"another multi-line field", log + "2026-12-01T16:37:36.000+0100 [DEBUG] provider: request\n" +
			"  body=\n" +
			"  | {\"tf.test.api.token\": \"" + secret + "\"}\n", 9},
	}
	for _, leak := range leaks {
		if line := lineContaining(withoutTestConfiguration(leak.content), secret); line != leak.line {
			t.Errorf("%s: want the leak found on line %d, got %d", leak.name, leak.line, line)
		}
	}
}
