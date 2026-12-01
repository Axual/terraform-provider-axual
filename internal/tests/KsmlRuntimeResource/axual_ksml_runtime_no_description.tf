# `description` and `schema_registries` are left out: the PATCH clears them with a null description
# and an empty list.
resource "axual_ksml_runtime" "tf_test_ksml_runtime" {
  instance_id = data.axual_instance.test_instance.id
  cluster_id  = local.cluster_id
  url         = local.ksml_runtime_url
  name        = "tf-test-ksml-runtime"
  owners      = data.axual_group.test_group.id
}
