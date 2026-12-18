# The secret moves back to configs with a new plain value; api.key is deleted, which
# secret_configs_wo = {} says on purpose.
resource "axual_application_deployment" "secret" {
  application       = axual_application.secret.id
  environment       = axual_environment.secret.id
  target_id         = data.axual_connect_cluster.secret.id
  target_version    = local.connect_plugin_version
  autostart         = false
  configs           = merge(local.secret_plain_configs, { "errors.tolerance" = "none", "tf.test.api.token" = "tf-acc-plain-token" })
  secret_configs_wo = {}
  depends_on        = [axual_topic_config.secret]
}
