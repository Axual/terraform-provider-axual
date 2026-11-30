resource "axual_group" "kc_deployers" {
  name          = "tf-test-kc-deployers"
  phone_number  = "+6112356789"
  email_address = "tf-test-kc@axual.com"
  # The test user stays a member of the owner group: Platform Manager 16.0.5 answers 403 to a Tenant Admin who
  # reads a Kafka Connect cluster of a group they are not in.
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
