resource "axual_topic" "tf-test-topic" {
  name             = "test-topic"
  key_type         = "String"
  value_type       = "String"
  owners           = data.axual_group.test_group.id
  retention_policy = "delete"
  properties       = {}
  description      = "Demo of deploying a topic config via Terraform"
}

resource "axual_topic_config" "tf-topic-config" {
  partitions     = 1
  retention_time = 864000
  topic          = axual_topic.tf-test-topic.id
  environment    = axual_environment.tf-test-env.id
  properties     = { "segment.ms" = "600012", "retention.bytes" = "-1" }
}

resource "axual_application_access_grant" "tf-test-application-access-grant" {
  application  = axual_application.tf-test-app.id
  topic        = axual_topic.tf-test-topic.id
  environment  = axual_environment.tf-test-env.id
  access_type  = "PRODUCER"
  topic_config = axual_topic_config.tf-topic-config.id
}

resource "axual_application_access_grant_decision" "tf-test-application-access-grant-approval" {
  application       = axual_application_access_grant.tf-test-application-access-grant.application
  topic             = axual_application_access_grant.tf-test-application-access-grant.topic
  environment       = axual_application_access_grant.tf-test-application-access-grant.environment
  access_type       = axual_application_access_grant.tf-test-application-access-grant.access_type
  decision          = "APPROVED"
  revoke_on_destroy = true
}

# Wait for principal activation to propagate through the platform's search index before the deployment
# pre-flight check. Anchored to the approval so it runs alongside (and just after) principal Create.
resource "time_sleep" "wait_for_principal_activation" {
  depends_on      = [axual_application_access_grant_decision.tf-test-application-access-grant-approval]
  create_duration = "5s"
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
    "tasks.max"                   = "1",
    "errors.log.include.messages" = "false",
    "errors.log.enable"           = "false",
    "errors.retry.timeout"        = "0",
    "errors.retry.delay.max.ms"   = "60000",
    "errors.tolerance"            = "none",
  }
  access_grants = [axual_application_access_grant_decision.tf-test-application-access-grant-approval.grant_id]
  depends_on    = [time_sleep.wait_for_principal_activation]
}
