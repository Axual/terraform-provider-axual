# A KC+SASL connector on a Kafka Connect cluster that this configuration registers (copied from
# ApplicationDeploymentStateResource/kc_sasl_*.tf, with target_id = axual_connect_cluster.run.id).
# The credential can only be created once the deployment and its target exist, so the deployment
# comes first with autostart = false.

resource "axual_environment" "kc_sasl" {
  name                 = "tf-ccr-kc-run-sasl"
  short_name           = "tfccrkcrunsasl"
  description          = "axual_connect_cluster KC+SASL test environment"
  color                = "#19b9be"
  visibility           = "Public"
  authorization_issuer = "Stream owner"
  instance             = data.axual_instance.test_instance.id
  owners               = data.axual_group.test_group.id
}

resource "axual_topic" "kc_sasl" {
  name             = "tf-ccr-kc-run-sasl-topic"
  key_type         = "String"
  value_type       = "String"
  owners           = data.axual_group.test_group.id
  retention_policy = "delete"
  properties       = {}
  description      = "axual_connect_cluster KC+SASL test topic"
}

resource "axual_topic_config" "kc_sasl" {
  partitions     = 1
  retention_time = 864000
  topic          = axual_topic.kc_sasl.id
  environment    = axual_environment.kc_sasl.id
  properties     = { "segment.ms" = "600012", "retention.bytes" = "-1" }
}

resource "axual_application" "kc_sasl" {
  name              = "tf-test-app-ccr-kc-run-sasl"
  application_type  = "Connector"
  application_class = "io.axual.connect.plugins.http.HttpSinkConnector"
  short_name        = "tfccrkcrunsaslapp"
  application_id    = "tf.test.ccr.kc.run.sasl"
  owners            = data.axual_group.test_group.id
  type              = "SINK"
  visibility        = "Public"
  description       = "axual_connect_cluster KC+SASL test application"
}

resource "axual_application_deployment" "kc_sasl" {
  application    = axual_application.kc_sasl.id
  environment    = axual_environment.kc_sasl.id
  target_id      = axual_connect_cluster.run.id
  target_version = local.connect_plugin_version
  autostart      = false
  configs = {
    "topics"          = "tf-ccr-kc-run-sasl-topic",
    "endpoint"        = local.http_sink_endpoint,
    "key.converter"   = "org.apache.kafka.connect.storage.StringConverter",
    "value.converter" = "org.apache.kafka.connect.storage.StringConverter",
    "tasks.max"       = "1",
  }
}

resource "axual_application_credential" "kc_sasl" {
  environment            = axual_environment.kc_sasl.id
  application            = axual_application.kc_sasl.id
  target                 = "KAFKA"
  application_deployment = axual_application_deployment.kc_sasl.id
}

# After the credential, so a destroy revokes the grant before it deletes the credential.
resource "axual_application_access_grant" "kc_sasl" {
  application            = axual_application.kc_sasl.id
  topic                  = axual_topic.kc_sasl.id
  environment            = axual_environment.kc_sasl.id
  access_type            = "CONSUMER"
  topic_config           = axual_topic_config.kc_sasl.id
  application_credential = axual_application_credential.kc_sasl.id
}

resource "axual_application_access_grant_decision" "kc_sasl" {
  application       = axual_application_access_grant.kc_sasl.application
  topic             = axual_application_access_grant.kc_sasl.topic
  environment       = axual_application_access_grant.kc_sasl.environment
  access_type       = axual_application_access_grant.kc_sasl.access_type
  decision          = "APPROVED"
  revoke_on_destroy = true
}

resource "axual_application_deployment_state" "kc_sasl" {
  application_deployment = axual_application_deployment.kc_sasl.id
  state                  = "RUNNING"
  access_grants          = [axual_application_access_grant_decision.kc_sasl.grant_id]
}
