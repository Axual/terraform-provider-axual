# Platform Manager refuses `topics` as a secret, so the plan fails and names the key.
resource "axual_application_deployment" "secret" {
  application    = axual_application.secret.id
  environment    = axual_environment.secret.id
  target_id      = data.axual_connect_cluster.secret.id
  target_version = "1.0.0"
  autostart      = false
  configs = {
    "endpoint"         = "http://http-sink-target.kafka.svc.cluster.local:8080/",
    "key.converter"    = "org.apache.kafka.connect.storage.StringConverter",
    "value.converter"  = "org.apache.kafka.connect.storage.StringConverter",
    "tasks.max"        = "1",
    "errors.tolerance" = "none",
  }
  secret_configs_wo = {
    "tf.test.api.token" = "tf-acc-secret-two-91c4",
    "topics"            = "tf-ad-secret-topic",
  }
  secret_configs_wo_version = 2
  depends_on                = [axual_topic_config.secret]
}
