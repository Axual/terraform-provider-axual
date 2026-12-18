resource "axual_connect_cluster" "run" {
  instance_id          = local.connect_cluster_instance_id
  cluster_id           = local.connect_cluster_cluster_id
  name                 = "tf-test-kc-run-sasl"
  connect_url          = local.connect_url
  connect_api          = local.connect_api
  auth_method          = "SASL_SCRAM"
  owner_group_id       = data.axual_group.test_group.id
  authorized_group_ids = [data.axual_group.test_group.id]
  vault = {
    url          = local.vault_url
    path         = local.vault_path
    approle_path = local.vault_approle_path
    role_id      = local.vault_role_id
    secret_id    = local.vault_secret_id
  }
}
