resource "axual_application_deployment" "ksml_axual_application_deployment" {
  environment     = axual_environment.tf-test-ksml-env.id
  application     = axual_application.tf-test-ksml-app.id
  definition      = file("definitions/ksml-definition.yaml")
  deployment_size = "M"
  restart_policy = "invalid_policy"
  access_grants = [axual_application_access_grant_decision.tf-test-ksml-application-access-grant-approval.grant_id]
}
