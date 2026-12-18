resource "axual_application_deployment" "kc_tls" {
  application    = axual_application.kc_tls.id
  environment    = axual_environment.kc_tls.id
  target_id      = data.axual_connect_cluster.kc_tls.id
  target_version = local.connect_plugin_version
  autostart      = false
  configs = {
    "topics"           = "tf-ds-kc-tls-topic",
    "endpoint"         = local.http_sink_endpoint,
    "key.converter"    = "org.apache.kafka.connect.storage.StringConverter",
    "value.converter"  = "org.apache.kafka.connect.storage.StringConverter",
    "tasks.max"        = "1",
    "errors.tolerance" = "none",
  }
}
