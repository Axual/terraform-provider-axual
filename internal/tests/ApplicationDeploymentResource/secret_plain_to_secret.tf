# Migration: a plain config moves to secret_configs_wo and leaves the state.
resource "axual_application_deployment" "secret" {
  application               = axual_application.secret.id
  environment               = axual_environment.secret.id
  target_id                 = data.axual_connect_cluster.secret.id
  target_version            = local.connect_plugin_version
  autostart                 = false
  configs                   = merge(local.secret_plain_configs, { "errors.tolerance" = "none" })
  secret_configs_wo         = { "tf.test.api.token" = "tf-acc-plain-token" }
  secret_configs_wo_version = 3
  depends_on                = [axual_topic_config.secret]
}
