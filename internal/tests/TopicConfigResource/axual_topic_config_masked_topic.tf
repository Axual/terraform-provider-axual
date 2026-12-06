resource "axual_topic" "tf-test-topic" {
  name             = "test-topic-masked"
  key_type         = "AVRO"
  key_schema       = axual_schema_version.test_key_v1.schema_id
  value_type       = "AVRO"
  value_schema     = axual_schema_version.test_value_v1.schema_id
  owners           = data.axual_group.test_group.id
  retention_policy = "delete"
  description      = "Topic for the masked fields tests"
  properties       = {}
}
