resource "axual_application_deployment_state" "kc_tls" {
  application_deployment = axual_application_deployment.kc_tls.id
  state                  = "STOPPED"
  access_grants          = [axual_application_access_grant_decision.kc_tls.grant_id]
}
