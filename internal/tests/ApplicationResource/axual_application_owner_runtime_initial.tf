locals {
  application_owner         = data.axual_group.test_group.id
  runtime_authorized_groups = [data.axual_group.test_group.id]
}
