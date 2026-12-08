resource "axual_application_principal" "connector_axual_application_principal" {
  environment = axual_environment.tf-test-env.id
  application = axual_application.tf-test-app.id
  principal   = file("{{CERTS}}/connector_cert_rotated.cer")
  private_key = file("{{CERTS}}/connector_cert_rotated.key")
  active = true
}

resource "axual_application_access_grant" "tf-test-application-access-grant" {
  application           = axual_application.tf-test-app.id
  topic                 = axual_topic.tf-test-topic.id
  environment           = axual_environment.tf-test-env.id
  access_type           = "PRODUCER"
  application_principal = axual_application_principal.connector_axual_application_principal.id
  topic_config          = axual_topic_config.tf-topic-config.id
}

resource "axual_application_access_grant_decision" "tf-test-application-access-grant-approval" {
  application       = axual_application_access_grant.tf-test-application-access-grant.application
  topic             = axual_application_access_grant.tf-test-application-access-grant.topic
  environment       = axual_application_access_grant.tf-test-application-access-grant.environment
  access_type       = axual_application_access_grant.tf-test-application-access-grant.access_type
  decision          = "APPROVED"
  revoke_on_destroy = true
}

# Wait for activation propagation in the platform's search index before the deployment pre-flight check.
resource "time_sleep" "wait_for_principal_activation" {
  depends_on      = [axual_application_principal.connector_axual_application_principal]
  create_duration = "3s"
  triggers = {
    principal_pem = axual_application_principal.connector_axual_application_principal.principal
  }
}

resource "axual_application_deployment" "connector_axual_application_deployment" {
  environment = axual_environment.tf-test-env.id
  application = axual_application.tf-test-app.id
  configs = {
    "logger.name"                 = "tflogger",
    "throughput"                  = "10",
    "topic"                       = "test-topic",
    "key.converter"               = "StringConverter",
    "value.converter"             = "StringConverter",
    "config.action.reload"        = "restart",
    "tasks.max"                   = "2",
    "errors.log.include.messages" = "false",
    "errors.log.enable"           = "false",
    "errors.retry.timeout"        = "0",
    "errors.retry.delay.max.ms"   = "60000",
    "errors.tolerance"            = "none",
  }
  access_grants = [axual_application_access_grant_decision.tf-test-application-access-grant-approval.grant_id]
  depends_on    = [time_sleep.wait_for_principal_activation]
}

