# Legacy Axual Connect (AC) with a certificate, in the original flow:
# axual_application_deployment.autostart = true (the default).
#
# Order: principal -> grant + approval -> deployment. Creating the deployment starts the connector,
# so the principal and the approved grant must exist first. When the new decision can't approve the
# grant (the platform doesn't offer approve to this user, for example with self-approval disabled, or
# the grant is Rejected), the apply fails and the deployment isn't created: approve the grant in the
# UI as another topic owner, then apply again.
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
  name                 = "tf-example-ac-tls-autostart"
  short_name           = "exactlsauto"
  description          = "AC+TLS connector with autostart"
  color                = "#19b9be"
  visibility           = "Public"
  authorization_issuer = "Stream owner"
  instance             = data.axual_instance.example.id
  owners               = data.axual_group.example.id
}

resource "axual_topic" "example" {
  name             = "tf-example-ac-tls-autostart"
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
  name              = "tf-example-ac-tls-autostart"
  application_type  = "Connector"
  application_class = "io.axual.connect.plugins.http.HttpSinkConnector"
  short_name        = "exactlsautoapp"
  application_id    = "tf.example.ac.tls.autostart"
  owners            = data.axual_group.example.id
  type              = "SINK"
  visibility        = "Public"
  description       = "AC+TLS connector with autostart"
}

# 1. The principal, active.
resource "axual_application_principal" "example" {
  environment = axual_environment.example.id
  application = axual_application.example.id
  principal   = file("certs/connector-cert.pem")        # the connector's certificate (chain), PEM
  private_key = file("certs/connector-private-key.key") # the connector's private key, PEM
  active      = true
}

# 2. Topic access. application_principal makes Terraform create the principal first, and revoke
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

# 3. The deployment: no target_id (legacy Axual Connect). Creating it starts the connector.
# access_grants makes Terraform approve the grant first. The apply stops before the start when a
# grant is not Approved.
resource "axual_application_deployment" "example" {
  application = axual_application.example.id
  environment = axual_environment.example.id
  configs = {
    "topics"          = axual_topic.example.name,
    "endpoint"        = "https://YOUR_HTTP_ENDPOINT/", # where the HTTP sink connector sends records
    "key.converter"   = "org.apache.kafka.connect.storage.StringConverter",
    "value.converter" = "org.apache.kafka.connect.storage.StringConverter",
    "tasks.max"       = "1",
  }
  access_grants = [axual_application_access_grant_decision.example.grant_id]
}
