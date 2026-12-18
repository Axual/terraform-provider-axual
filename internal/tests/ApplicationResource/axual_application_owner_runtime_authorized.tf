# One apply authorizes the new owner Group on the KSML runtime and changes the owner.
locals {
  application_owner         = axual_group.tf_test_owner_change_group.id
  runtime_authorized_groups = [data.axual_group.test_group.id, axual_group.tf_test_owner_change_group.id]
}
