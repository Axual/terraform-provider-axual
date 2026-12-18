# The new owner Group. The test user is a member, so it can still delete the application after the change.
resource "axual_group" "tf_test_owner_change_group" {
  name          = "tf-test-owner-change-group"
  phone_number  = "+31612345678"
  email_address = "tf.test.owner.change@axual.com"
  members       = [data.axual_user.test_user.id]
}

resource "axual_environment" "tf_test_owner_change_env" {
  name                 = "tf-owner-change"
  short_name           = "tfownerchange"
  description          = "Environment of the application owner change test"
  color                = "#19b9be"
  visibility           = "Public"
  authorization_issuer = "Stream owner"
  instance             = data.axual_instance.test_instance.id
  owners               = data.axual_group.test_group.id
}

resource "axual_ksml_runtime" "tf_test_owner_change_runtime" {
  instance_id       = data.axual_instance.test_instance.id
  cluster_id        = local.cluster_id
  url               = local.ksml_runtime_url
  name              = "tf-test-owner-change-runtime"
  owners            = data.axual_group.test_group.id
  authorized_groups = local.runtime_authorized_groups
}

resource "axual_application" "tf_test_owner_change_app" {
  name             = "tf-test-owner-change-app"
  application_type = "Ksml"
  short_name       = "tf_test_owner_change_app"
  application_id   = "tf.test.owner.change.app"
  owners           = local.application_owner
  visibility       = "Public"
  description      = "Application of the owner change test"
  # Platform Manager checks a new owner against the authorized Groups of the runtime: change the runtime first.
  depends_on = [axual_ksml_runtime.tf_test_owner_change_runtime]
}

# Platform Manager creates a deployment only for an application with a principal on its environment.
resource "axual_application_principal" "tf_test_owner_change_principal" {
  environment = axual_environment.tf_test_owner_change_env.id
  application = axual_application.tf_test_owner_change_app.id
  principal   = file("{{CERTS}}/generic_application_2.cer")
  private_key = file("{{CERTS}}/generic_application_2.key")
}

# Created and never started (no definition, autostart off), so the test needs no access grant.
resource "axual_application_deployment" "tf_test_owner_change_deployment" {
  environment     = axual_environment.tf_test_owner_change_env.id
  application     = axual_application.tf_test_owner_change_app.id
  target_id       = axual_ksml_runtime.tf_test_owner_change_runtime.id
  deployment_size = "S"
  restart_policy  = "on_exit"
  autostart       = false
  depends_on      = [axual_application_principal.tf_test_owner_change_principal]
}
