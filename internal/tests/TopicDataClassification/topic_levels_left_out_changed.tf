resource "axual_topic" "classified" {
  name             = "tf-test-classified-topic"
  key_type         = "String"
  value_type       = "String"
  owners           = data.axual_group.test_group.id
  retention_policy = "delete"
  description      = "Changed topic with data classification"
}
