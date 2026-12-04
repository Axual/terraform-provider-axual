package TopicDataClassification

import (
	"regexp"
	"testing"

	. "axual.com/terraform-provider-axual/internal/tests"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const topic = "axual_topic.classified"

// TestTopicDataClassification sets the confidentiality and integrity levels of a topic. It switches data
// classification on in the tenant and makes its own levels, so it runs only with tenantSettingsTests: true.
func TestTopicDataClassification(t *testing.T) {
	ids := DataClassificationLevels(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetProvider() + GetFile("levels.tf", "topic_levels_a.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.axual_confidentiality_level.a", "id", ids["tf-test-conf-a"]),
					resource.TestCheckResourceAttr("data.axual_confidentiality_level.a", "description", "Terraform test level"),
					resource.TestCheckResourceAttr("data.axual_confidentiality_level.a", "color", "#336699"),
					resource.TestCheckResourceAttr("data.axual_integrity_level.b", "id", ids["tf-test-int-b"]),
					resource.TestCheckResourceAttr(topic, "confidentiality", ids["tf-test-conf-a"]),
					resource.TestCheckResourceAttr(topic, "integrity", ids["tf-test-int-a"]),
					CheckTopicLevels("tf-test-classified-topic", "tf-test-conf-a", "tf-test-int-a"),
				),
			},
			{
				ResourceName:      topic,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// A level set outside Terraform is kept when the configuration leaves the levels out.
				PreConfig: func() { SetTopicConfidentiality(t, "tf-test-classified-topic", ids["tf-test-conf-b"]) },
				Config:    GetProvider() + GetFile("levels.tf", "topic_levels_left_out.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(topic, "confidentiality", ids["tf-test-conf-b"]),
					resource.TestCheckResourceAttr(topic, "integrity", ids["tf-test-int-a"]),
				),
			},
			{
				// An update of another attribute keeps the levels.
				Config: GetProvider() + GetFile("levels.tf", "topic_levels_left_out_changed.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(topic, "description", "Changed topic with data classification"),
					resource.TestCheckResourceAttr(topic, "confidentiality", ids["tf-test-conf-b"]),
					CheckTopicLevels("tf-test-classified-topic", "tf-test-conf-b", "tf-test-int-a"),
				),
			},
			{
				// A configured level that differs from the one in Platform Manager is a change.
				Config: GetProvider() + GetFile("levels.tf", "topic_levels_a.tf"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(topic, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(topic, "confidentiality", ids["tf-test-conf-a"]),
					CheckTopicLevels("tf-test-classified-topic", "tf-test-conf-a", "tf-test-int-a"),
				),
			},
			{
				Config: GetProvider() + GetFile("levels.tf", "topic_levels_b.tf", "topic_data_source.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(topic, "confidentiality", ids["tf-test-conf-b"]),
					resource.TestCheckResourceAttr(topic, "integrity", ids["tf-test-int-b"]),
					CheckTopicLevels("tf-test-classified-topic", "tf-test-conf-b", "tf-test-int-b"),
					resource.TestCheckResourceAttr("data.axual_topic.classified", "confidentiality", ids["tf-test-conf-b"]),
					resource.TestCheckResourceAttr("data.axual_topic.classified", "integrity", ids["tf-test-int-b"]),
				),
			},
			{
				// An integrity level as confidentiality fails the plan. Platform Manager would ignore it.
				Config:      GetProvider() + GetFile("levels.tf", "topic_levels_wrong_id.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Unknown confidentiality level`),
			},
			{
				Config:      GetProvider() + GetFile("levels.tf", "topic_levels_b.tf", "level_not_found.tf"),
				ExpectError: regexp.MustCompile(`No confidentiality level resources found with name 'tf-test-conf-missing'`),
			},
			{
				// A level of a new topic while data classification is off fails the plan: Platform Manager would
				// create the topic without it.
				PreConfig:   func() { SetDataClassificationOff(t) },
				Config:      GetProvider() + GetFile("levels.tf", "topic_levels_b.tf", "topic_levels_new.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Data classification is off`),
			},
			{
				// Data classification is still off: a level change of an existing topic works.
				Config: GetProvider() + GetFile("levels.tf", "topic_levels_a.tf"),
				Check: resource.ComposeTestCheckFunc(
					CheckTopicLevels("tf-test-classified-topic", "tf-test-conf-a", "tf-test-int-a"),
				),
			},
			{
				Destroy: true,
				Config:  GetProvider() + GetFile("levels.tf", "topic_levels_a.tf"),
			},
		},
	})
}
