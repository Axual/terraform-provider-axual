resource "axual_topic_config" "masked" {
  partitions           = 1
  retention_time       = 864001
  topic                = axual_topic.tf-test-topic.id
  environment          = axual_environment.tf-test-env.id
  key_schema_version   = axual_schema_version.test_key_v2.id
  value_schema_version = axual_schema_version.test_value_v1.id
  properties           = {}
  masked_key_fields    = {}
  masked_value_fields = {
    "gitops1" = {}
  }
  depends_on = [axual_schema_masked_fields.value]
}
