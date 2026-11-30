resource "axual_connect_cluster" "kc" {
  instance_id    = "instance"
  cluster_id     = "cluster"
  name           = "tf-test-kc-invalid"
  connect_url    = "http://connect:8083"
  auth_method    = "MTLS"
  owner_group_id = "owner"
  connect_api = {
    authentication = "BASIC_AUTH"
    username       = "admin"
  }
  vault = {
    url       = "http://vault:8200"
    path      = "connectors"
    role_id   = "role"
    secret_id = "secret"
  }
}
