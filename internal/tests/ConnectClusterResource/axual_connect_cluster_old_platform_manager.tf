resource "axual_connect_cluster" "kc" {
  instance_id    = data.axual_instance.test_instance.id
  cluster_id     = "cluster"
  name           = "tf-test-kc-old"
  connect_url    = "http://connect:8083"
  auth_method    = "MTLS"
  owner_group_id = data.axual_group.test_group.id
  vault = {
    url       = "http://vault:8200"
    path      = "connectors"
    role_id   = "role"
    secret_id = "secret"
  }
}
