resource "axual_application_deployment" "ksml_axual_application_deployment" {
  environment     = axual_environment.tf-test-ksml-env.id
  application     = axual_application.tf-test-ksml-app.id
  deployment_size = "M"
  restart_policy  = "on_exit"
  access_grants   = [axual_application_access_grant_decision.tf-test-ksml-application-access-grant-approval.grant_id]
}
