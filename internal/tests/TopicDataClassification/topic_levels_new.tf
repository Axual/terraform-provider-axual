resource "axual_topic" "classified_new" {
  name             = "tf-test-classified-topic-new"
  key_type         = "String"
  value_type       = "String"
  owners           = data.axual_group.test_group.id
  retention_policy = "delete"
  confidentiality  = data.axual_confidentiality_level.a.id
  integrity        = data.axual_integrity_level.a.id
}
