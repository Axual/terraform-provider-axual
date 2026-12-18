# The configuration of an imported deployment, without its secrets: the plan warns, and the apply
# stops instead of deleting them from the Vault. terraform destroy still works.
resource "axual_application_deployment" "secret" {
  application    = axual_application.secret.id
  environment    = axual_environment.secret.id
  target_id      = data.axual_connect_cluster.secret.id
  target_version = local.connect_plugin_version
  autostart      = false
  configs        = merge(local.secret_plain_configs, { "errors.tolerance" = "none" })
  depends_on     = [axual_topic_config.secret]
}
