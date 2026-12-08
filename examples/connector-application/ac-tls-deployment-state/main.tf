# Legacy Axual Connect (AC) with a certificate, with axual_application_deployment.autostart = false
# and an axual_application_deployment_state that starts and stops the connector.
#
# Order: deployment -> principal -> grant + approval -> deployment state.
#
# Replace every YOUR_* and CHANGEME value below, and put the connector's certificate and private key
# (PEM) in a certs/ folder next to this file. This example uses its own directory, and therefore its
# own terraform.tfstate.

data "axual_instance" "example" {
  short_name = "CHANGEME" # short name of an existing instance
}

data "axual_group" "example" {
  name = "YOUR_GROUP_NAME" # an existing group; it owns everything below
}

resource "axual_environment" "example" {
  name                 = "tf-example-ac-tls-deployment-state"
  short_name           = "exactlsstate"
  description          = "AC+TLS connector with a deployment state"
  color                = "#19b9be"
  visibility           = "Public"
  authorization_issuer = "Stream owner"
  instance             = data.axual_instance.example.id
  owners               = data.axual_group.example.id
}

resource "axual_topic" "example" {
  name             = "tf-example-ac-tls-deployment-state"
  key_type         = "String"
  value_type       = "String"
  owners           = data.axual_group.example.id
  retention_policy = "delete"
  properties       = {}
  description      = "Topic the AC+TLS connector reads"
}

resource "axual_topic_config" "example" {
  partitions     = 1
  retention_time = 864000
  topic          = axual_topic.example.id
  environment    = axual_environment.example.id
  properties     = { "segment.ms" = "600012", "retention.bytes" = "-1" }
}

resource "axual_application" "example" {
  name              = "tf-example-ac-tls-deployment-state"
  application_type  = "Connector"
  application_class = "io.axual.connect.plugins.http.HttpSinkConnector"
  short_name        = "exactlsstateapp"
  application_id    = "tf.example.ac.tls.state"
  owners            = data.axual_group.example.id
  type              = "SINK"
  visibility        = "Public"
  description       = "AC+TLS connector with a deployment state"
}

# 1. The deployment: no target_id (legacy Axual Connect). It stores the configs and does not start.
resource "axual_application_deployment" "example" {
  application = axual_application.example.id
  environment = axual_environment.example.id
  autostart   = false
  configs = {
    "topics"          = axual_topic.example.name,
    "endpoint"        = "https://YOUR_HTTP_ENDPOINT/", # where the HTTP sink connector sends records
    "key.converter"   = "org.apache.kafka.connect.storage.StringConverter",
    "value.converter" = "org.apache.kafka.connect.storage.StringConverter",
    "tasks.max"       = "1",
  }
}

# 2. The principal, active.
resource "axual_application_principal" "example" {
  environment            = axual_environment.example.id
  application            = axual_application.example.id
  principal              = file("certs/connector-cert.pem")        # the connector's certificate (chain), PEM
  private_key            = file("certs/connector-private-key.key") # the connector's private key, PEM
  active                 = true
  application_deployment = axual_application_deployment.example.id
}

# 3. Topic access. application_principal makes Terraform create the principal first, and revoke
# the grant before it deletes the principal.
resource "axual_application_access_grant" "example" {
  application           = axual_application.example.id
  topic                 = axual_topic.example.id
  environment           = axual_environment.example.id
  access_type           = "CONSUMER"
  topic_config          = axual_topic_config.example.id
  application_principal = axual_application_principal.example.id
}

resource "axual_application_access_grant_decision" "example" {
  grant_id = axual_application_access_grant.example.id
  decision = "APPROVED"
}

# 4. Run it. To stop the connector, change state to "STOPPED" and apply. Removing this resource
# stops the connector and removes it from the Connect cluster. access_grants makes Terraform approve
# the grant before the start, and stop the connector before it revokes the grant.
resource "axual_application_deployment_state" "example" {
  application_deployment = axual_application_deployment.example.id
  state                  = "RUNNING"
  access_grants          = [axual_application_access_grant_decision.example.grant_id]
}

output "current_state" {
  value = axual_application_deployment_state.example.current_state
}
