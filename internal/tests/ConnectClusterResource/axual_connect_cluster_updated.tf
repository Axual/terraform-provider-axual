resource "axual_group" "kc_deployers" {
  name          = "tf-test-kc-deployers"
  phone_number  = "+6112356789"
  email_address = "tf-test-kc@axual.com"
  # The owner group needs a member: Platform Manager 16.0.x and 17.0.0 answer 403 when a Kafka Connect
  # cluster's groups have no members (AXPD-12888).
  members = [data.axual_user.test_user.id]
}

resource "axual_connect_cluster" "kc" {
  instance_id          = local.connect_cluster_instance_id
  cluster_id           = local.connect_cluster_cluster_id
  name                 = "tf-test-kc-one"
  description          = "Changed by the Terraform tests"
  connect_url          = local.connect_url
  auth_method          = "SASL_SCRAM"
  owner_group_id       = data.axual_group.test_group.id
  authorized_group_ids = [data.axual_group.test_group.id, axual_group.kc_deployers.id]
  vault = {
    url          = local.vault_url
    path         = local.vault_path
    approle_path = local.vault_approle_path
    role_id      = local.vault_role_id
    secret_id    = local.vault_secret_id
  }
}
