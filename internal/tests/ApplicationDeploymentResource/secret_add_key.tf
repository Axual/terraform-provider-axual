# A second secret key, without a version bump: the new key is sent with its value.
resource "axual_application_deployment" "secret" {
  application    = axual_application.secret.id
  environment    = axual_environment.secret.id
  target_id      = data.axual_connect_cluster.secret.id
  target_version = local.connect_plugin_version
  autostart      = false
  configs        = merge(local.secret_plain_configs, { "errors.tolerance" = "none" })
  secret_configs_wo = {
    "tf.test.api.token" = "tf-acc-secret-two-91c4",
    "tf.test.api.key"   = "tf-acc-secret-three-b20e",
  }
  secret_configs_wo_version = 2
  depends_on                = [axual_topic_config.secret]
}
