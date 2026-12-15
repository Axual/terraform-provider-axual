terraform {
  required_providers {
    axual = {
      source  = "Axual/axual"
      version = ">= 3.4.0" # the first release with the link attributes topic_config and application_principal
    }
  }
}

# Provider Configuration for local Axual platform installation

# Username and password authentication is deprecated. This guide still uses it so that
# each team is visibly a separate identity. For production, give each team its own
# service account instead - see the "Service account authentication" guide.
provider "axual" {
  # (String) URL that will be used by the client for all resource requests
  apiurl = "https://platform.local/api"
  # (String) Axual realm used for the requests
  realm = "local"
  # (String) Username for all requests. Will be used to acquire a token. It can be omitted if the environment variable AXUAL_AUTH_USERNAME is used.
  username = "application_team"
  # (String, Sensitive) Password belonging to the user. It can be omitted if the environment variable AXUAL_AUTH_PASSWORD is used.
  password = "<Change to application team password>"
  # (String) Client ID to be used for OAUTH
  client_id = "self-service"
  # (String) Token url
  authurl = "https://platform.local/auth/realms/local/protocol/openid-connect/token"
  # (List of String) OAuth authorization server scopes
  scopes = ["openid", "profile", "email"]
}
