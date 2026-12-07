resource "axual_topic" "classified" {
  name             = "tf-test-classified-topic"
  key_type         = "String"
  value_type       = "String"
  owners           = data.axual_group.test_group.id
  retention_policy = "delete"
  description      = "Topic with data classification"
  confidentiality  = data.axual_confidentiality_level.b.id
  integrity        = data.axual_integrity_level.b.id
}
