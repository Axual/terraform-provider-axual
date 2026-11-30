# A Connector on a registered Kafka Connect cluster, the only target that stores secrets in a Vault.
# The deployment is never started (autostart = false), so it needs no principal or grant.

resource "axual_environment" "secret" {
  name                 = "tf-ad-secret"
  short_name           = "tfadsecret"
  description          = "axual_application_deployment secret_configs_wo test environment"
  color                = "#19b9be"
  visibility           = "Public"
  authorization_issuer = "Stream owner"
  instance             = data.axual_instance.test_instance.id
  owners               = data.axual_group.test_group.id
}

resource "axual_topic" "secret" {
  name             = "tf-ad-secret-topic"
  key_type         = "String"
  value_type       = "String"
  owners           = data.axual_group.test_group.id
  retention_policy = "delete"
  properties       = {}
  description      = "axual_application_deployment secret_configs_wo test topic"
}

resource "axual_topic_config" "secret" {
  partitions     = 1
  retention_time = 864000
  topic          = axual_topic.secret.id
  environment    = axual_environment.secret.id
  properties     = { "segment.ms" = "600012", "retention.bytes" = "-1" }
}

resource "axual_application" "secret" {
  name              = "tf-test-app-ad-secret"
  application_type  = "Connector"
  application_class = "io.axual.connect.plugins.http.HttpSinkConnector"
  short_name        = "tfadsecretapp"
  application_id    = "tf.test.ad.secret"
  owners            = data.axual_group.test_group.id
  type              = "SINK"
  visibility        = "Public"
  description       = "axual_application_deployment secret_configs_wo test application"
}

data "axual_connect_cluster" "secret" {
  instance_id = local.connect_cluster_instance_id
  cluster_id  = local.connect_cluster_cluster_id
  id          = local.connect_cluster_mtls_id
}

locals {
  secret_plain_configs = {
    "topics"          = "tf-ad-secret-topic",
    "endpoint"        = "http://http-sink-target.kafka.svc.cluster.local:8080/",
    "key.converter"   = "org.apache.kafka.connect.storage.StringConverter",
    "value.converter" = "org.apache.kafka.connect.storage.StringConverter",
    "tasks.max"       = "1",
  }
}
