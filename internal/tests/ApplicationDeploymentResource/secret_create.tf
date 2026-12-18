resource "axual_application_deployment" "secret" {
  application               = axual_application.secret.id
  environment               = axual_environment.secret.id
  target_id                 = data.axual_connect_cluster.secret.id
  target_version            = local.connect_plugin_version
  autostart                 = false
  configs                   = local.secret_plain_configs
  secret_configs_wo         = { "tf.test.api.token" = "tf-acc-secret-one-7f3a" }
  secret_configs_wo_version = 1
  depends_on                = [axual_topic_config.secret]
}
