resource "axual_group" "kc_deployers" {
  name          = "tf-test-kc-deployers"
  phone_number  = "+6112356789"
  email_address = "tf-test-kc@axual.com"
  members       = [data.axual_user.test_user.id]
}

resource "axual_connect_cluster" "kc" {
  instance_id          = local.connect_cluster_instance_id
  cluster_id           = local.connect_cluster_cluster_id
  name                 = "tf-test-kc-one"
  connect_url          = local.connect_url
  auth_method          = "MTLS"
  owner_group_id       = axual_group.kc_deployers.id
  authorized_group_ids = []
  connect_api = {
    authentication = "BASIC_AUTH"
    username       = "tf-test-user"
    password       = "tf-test-password"
  }
  vault = {
    url          = local.vault_url
    path         = local.vault_path
    approle_path = local.vault_approle_path
    role_id      = local.vault_role_id
    secret_id    = local.vault_secret_id
  }
}
