package TopicConfigResource

import (
	"regexp"
	"testing"

	. "axual.com/terraform-provider-axual/internal/tests"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestTopicConfigResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "partitions", "1"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "retention_time", "864000"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.segment.ms", "600012"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.retention.bytes", "-1"),
					resource.TestCheckResourceAttrPair("axual_topic_config.tf-topic-config", "topic", "axual_topic.tf-test-topic", "id"),
					resource.TestCheckResourceAttrPair("axual_topic_config.tf-topic-config", "environment", "axual_environment.tf-test-env", "id"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_updated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "retention_time", "864001"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.segment.ms", "600013"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.retention.bytes", "1"),
				),
			},
			{
				// Keys that Platform Manager accepts on every line, beyond the ones older providers allowed.
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_more_properties.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.compression.type", "lz4"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.delete.retention.ms", "86400000"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.segment.bytes", "104857600"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.message.timestamp.before.max.ms", "3600000"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_properties_removed.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "properties.%", "0"),
				),
			},
			{
				ResourceName:      "axual_topic_config.tf-topic-config",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// Import by name instead of ID
				ResourceName:      "axual_topic_config.tf-topic-config",
				ImportState:       true,
				ImportStateId:     "name:test-topic/tfdev",
				ImportStateVerify: true,
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_properties_removed.tf",
				),
			},
		},
	})
}

func TestTopicConfigInfiniteRetention(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { SkipWithoutInfiniteRetention(t) },
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_infinite_retention.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "retention_time", "-1"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "retention_time", "864000"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_infinite_retention.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config", "retention_time", "-1"),
				),
			},
			{
				ResourceName:      "axual_topic_config.tf-topic-config",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetProvider() + GetFile(
					"axual_topic_config_setup.tf", "axual_topic_config_infinite_retention.tf",
				),
			},
		},
	})
}

func TestTopicConfigAvroResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_avro_setup.tf",
					"axual_topic_config_avro_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "partitions", "1"),
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "retention_time", "864000"),
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "properties.segment.ms", "600012"),
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "properties.retention.bytes", "-1"),
					resource.TestCheckResourceAttrPair("axual_topic_config.example-with-schema-version", "key_schema_version", "axual_schema_version.test_key_v1", "id"),
					resource.TestCheckResourceAttrPair("axual_topic_config.example-with-schema-version", "value_schema_version", "axual_schema_version.test_value_v1", "id"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_avro_setup.tf",
					"axual_topic_config_avro_updated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "retention_time", "864001"),
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "properties.segment.ms", "600013"),
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "properties.retention.bytes", "2"),
					resource.TestCheckResourceAttrPair("axual_topic_config.example-with-schema-version", "key_schema_version", "axual_schema_version.test_key_v2", "id"),
					resource.TestCheckResourceAttrPair("axual_topic_config.example-with-schema-version", "value_schema_version", "axual_schema_version.test_value_v2", "id"),
				),
			},
			{
				// Platform Manager keeps the schema version, so removing it is refused at apply (the plan only warns,
				// so that a -replace or a destroy still works).
				Config: GetProvider() + GetFile(
					"axual_topic_config_avro_setup.tf",
					"axual_topic_config_avro_key_version_removed.tf",
				),
				ExpectError: regexp.MustCompile(`key_schema_version cannot be removed`),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_avro_setup.tf",
					"axual_topic_config_incompatible_avro_updated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "retention_time", "864001"),
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "properties.segment.ms", "600013"),
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "properties.retention.bytes", "2"),
					resource.TestCheckResourceAttrPair("axual_topic_config.example-with-schema-version", "key_schema_version", "axual_schema_version.test_key_v3", "id"),
					resource.TestCheckResourceAttrPair("axual_topic_config.example-with-schema-version", "value_schema_version", "axual_schema_version.test_value_v2", "id"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_avro_setup.tf",
					"axual_topic_config_avro_properties_removed.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.example-with-schema-version", "properties.%", "0"),
				),
			},
			{
				ResourceName:      "axual_topic_config.example-with-schema-version",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetProvider() + GetFile(
					"axual_topic_config_avro_setup.tf",
					"axual_topic_config_avro_properties_removed.tf",
				),
			},
		},
	})
}

func TestTopicConfigMixResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_mix_setup.tf",
					"axual_topic_config_mix_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "partitions", "2"),
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "retention_time", "864000"),
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "properties.segment.ms", "600012"),
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "properties.retention.bytes", "-1"),
					resource.TestCheckResourceAttrPair("axual_topic_config.tf_test_topic_config", "key_schema_version", "axual_schema_version.protobuf_v1", "id"),
					resource.TestCheckResourceAttrPair("axual_topic_config.tf_test_topic_config", "value_schema_version", "axual_schema_version.json_v1", "id"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_mix_setup.tf",
					"axual_topic_config_mix_updated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "retention_time", "864001"),
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "properties.segment.ms", "600013"),
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "properties.retention.bytes", "2"),
					resource.TestCheckResourceAttrPair("axual_topic_config.tf_test_topic_config", "key_schema_version", "axual_schema_version.protobuf_v2", "id"),
					resource.TestCheckResourceAttrPair("axual_topic_config.tf_test_topic_config", "value_schema_version", "axual_schema_version.json_v2", "id"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_mix_setup.tf",
					"axual_topic_config_mix_incompatible_updated.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "retention_time", "864001"),
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "properties.segment.ms", "600013"),
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "properties.retention.bytes", "2"),
					resource.TestCheckResourceAttrPair("axual_topic_config.tf_test_topic_config", "key_schema_version", "axual_schema_version.protobuf_v2", "id"),
					resource.TestCheckResourceAttrPair("axual_topic_config.tf_test_topic_config", "value_schema_version", "axual_schema_version.json_v3", "id"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_mix_setup.tf",
					"axual_topic_config_mix_properties_removed.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("axual_topic_config.tf_test_topic_config", "properties.%", "0"),
				),
			},
			{
				ResourceName:      "axual_topic_config.tf_test_topic_config",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetProvider() + GetFile(
					"axual_topic_config_mix_setup.tf",
					"axual_topic_config_mix_properties_removed.tf",
				),
			},
		},
	})
}

func TestTopicConfigImmutableFieldUpdateError(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_immutable_update_setup.tf",
					"axual_topic_config_immutable_update_initial.tf",
				),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("axual_topic_config.tf-topic-config-immutable", "topic", "axual_topic.tf-test-topic-1", "id"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config-immutable", "partitions", "1"),
					resource.TestCheckResourceAttr("axual_topic_config.tf-topic-config-immutable", "retention_time", "864000"),
				),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_immutable_update_setup.tf",
					"axual_topic_config_immutable_update_changed_topic.tf",
				),
				ExpectError: regexp.MustCompile("API does not allow updating the topic field"),
			},
			{
				Config: GetProvider() + GetFile(
					"axual_topic_config_immutable_update_setup.tf",
					"axual_topic_config_immutable_update_changed_partitions.tf",
				),
				ExpectError: regexp.MustCompile("API does not allow updating the partitions field"),
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config: GetProvider() + GetFile(
					"axual_topic_config_immutable_update_setup.tf",
					"axual_topic_config_immutable_update_initial.tf",
				),
			},
		},
	})
}

func TestTopicConfigMaskedFields(t *testing.T) {
	const name = "axual_topic_config.masked"
	files := func(more ...string) string {
		return GetProvider() + GetFile(append([]string{"axual_topic_config_avro_setup.tf", "axual_topic_config_masked_topic.tf"}, more...)...)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: GetProviderConfig(t).ProtoV6ProviderFactories,
		ExternalProviders:        GetProviderConfig(t).ExternalProviders,

		Steps: []resource.TestStep{
			{
				// A field of any version of the schema can be masked: timestamp is only in version 2.
				Config: files("axual_topic_config_masked_initial.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(name, "masked_key_fields.%", "2"),
					resource.TestCheckResourceAttr(name, "masked_key_fields.gitops1.strict", "true"),
					resource.TestCheckResourceAttr(name, "masked_key_fields.timestamp.strict", "false"),
					resource.TestCheckResourceAttr(name, "masked_value_fields.%", "1"),
					resource.TestCheckResourceAttr(name, "masked_value_fields.gitops1.strict", "false"),
					CheckTopicConfigMaskedFields(name, []string{"gitops1:strict", "timestamp"}, []string{"gitops1"}),
				),
			},
			{
				// Left out, the fields are kept, also the ones changed in Self-Service after this step.
				Config: files("axual_topic_config_masked_left_out.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(name, "masked_key_fields.%", "2"),
					resource.TestCheckResourceAttr(name, "masked_value_fields.gitops1.strict", "false"),
					MaskTopicConfigValueFields(name, "gitops1:strict"),
				),
			},
			{
				Config: files("axual_topic_config_masked_left_out_updated.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(name, "retention_time", "864001"),
					resource.TestCheckResourceAttr(name, "masked_key_fields.%", "2"),
					resource.TestCheckResourceAttr(name, "masked_value_fields.gitops1.strict", "true"),
					CheckTopicConfigMaskedFields(name, []string{"gitops1:strict", "timestamp"}, []string{"gitops1:strict"}),
				),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: files("axual_topic_config_masked_cleared.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(name, "masked_key_fields.%", "0"),
					resource.TestCheckResourceAttr(name, "masked_value_fields.%", "0"),
					CheckTopicConfigMaskedFields(name, nil, nil),
				),
			},
			{
				// A field that only the schema masks does not show on the topic config.
				Config: files("axual_topic_config_masked_cleared.tf", "axual_topic_config_masked_schema.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(name, "masked_value_fields.%", "0"),
					CheckSchemaMaskedFields("axual_schema_masked_fields.value", "schema", "gitops1:strict"),
				),
			},
			{
				// The plan only warns, because the same apply may make the schema less strict first. The apply fails.
				Config:      files("axual_topic_config_masked_less_strict.tf", "axual_topic_config_masked_schema.tf"),
				ExpectError: regexp.MustCompile(`Field is masked strictly on the schema`),
			},
			{
				Config: files("axual_topic_config_masked_also_on_schema.tf", "axual_topic_config_masked_schema.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(name, "masked_value_fields.%", "1"),
					resource.TestCheckResourceAttr(name, "masked_value_fields.gitops1.strict", "true"),
				),
			},
			{
				// The schema and the topic config are made less strict in one apply: depends_on changes the schema first.
				Config: files("axual_topic_config_masked_less_strict_after_schema.tf", "axual_topic_config_masked_schema_not_strict.tf"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(name, "masked_value_fields.gitops1.strict", "false"),
					CheckSchemaMaskedFields("axual_schema_masked_fields.value", "schema", "gitops1"),
				),
			},
			{
				Config:      files("axual_topic_config_masked_unknown_field.tf", "axual_topic_config_masked_schema.tf"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`"no_such_field" is not a field of any version of the schema`),
			},
			{
				// To ensure cleanup if one of the test cases had an error
				Destroy: true,
				Config:  files("axual_topic_config_masked_cleared.tf", "axual_topic_config_masked_schema.tf"),
			},
		},
	})
}
