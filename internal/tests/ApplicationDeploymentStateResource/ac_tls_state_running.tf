resource "axual_application_deployment_state" "ac_tls" {
  application_deployment = axual_application_deployment.ac_tls.id
  state                  = "RUNNING"
  access_grants          = [axual_application_access_grant_decision.ac_tls.grant_id]
}
