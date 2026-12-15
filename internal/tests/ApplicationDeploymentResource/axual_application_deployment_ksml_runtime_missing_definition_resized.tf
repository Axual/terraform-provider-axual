# Still no `definition`: only `deployment_size` changes. The deployment cannot start yet, so the update
# only warns.
resource "axual_application_deployment" "ksml_axual_application_deployment" {
  environment     = axual_environment.tf-test-ksml-env.id
  application     = axual_application.tf-test-ksml-app.id
  target_id       = axual_ksml_runtime.tf_test_ksml_runtime.id
  deployment_size = "L"
  restart_policy  = "on_exit"
  depends_on = [
    axual_application_access_grant_decision.tf-test-ksml-application-access-grant-approval,
  ]
}
