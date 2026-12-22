# The new owner Group is not among the authorized Groups of the KSML runtime of the deployment.
locals {
  application_owner         = axual_group.tf_test_owner_change_group.id
  runtime_authorized_groups = [data.axual_group.test_group.id]
}
