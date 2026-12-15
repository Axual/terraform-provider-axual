---
page_title: "Exporting existing resources with terraform query"
---

With `terraform query` you can turn resources that already exist in Axual Platform Manager, for
example resources created in the Self-Service UI, into Terraform configuration. Terraform finds the
resources for you, so you do not need to look up the ID of every resource.

This needs Terraform 1.14 or newer.

New to this? Start with the [Quick start](terraform-query-quick-start.md).

## When to use it

- You built resources by hand (in the UI or the API) and now want Terraform to manage them.
- You want to copy resources to another environment or another Axual installation.
- You want to split resources over the repositories of several teams, for example by owner group.
  Grant approvals and rejections belong to the topic team, so their `owners` filter is the owner of
  the topic (see the [Multi-Repo Guide](multi-repo.md)).

## Step 1: provider configuration

Use the normal provider configuration in a `.tf` file:

```terraform
terraform {
  required_providers {
    axual = {
      source  = "Axual/axual"
      version = ">= 3.3.0" # the first release with terraform query
    }
  }
}

provider "axual" {
  apiurl        = "https://self-service.example.com/api"
  authurl       = "https://self-service.example.com/auth/realms/axual/protocol/openid-connect/token"
  realm         = "axual"
  client_id     = "YOUR_SERVICE_ACCOUNT_CLIENT_ID"     # replace with your service account
  client_secret = "YOUR_SERVICE_ACCOUNT_CLIENT_SECRET" # replace with your service account secret
}
```

Service accounts need Platform Manager 16.0.0 or later. On Platform Manager 15.0.x, sign in with the
deprecated `username` and `password` instead, see the
[Service account authentication guide](service-account-authentication.md).

## Step 2: a query file

Put one `list` block per resource type in a file whose name ends in `.tfquery.hcl`. The `config`
block holds the filters. Leave it out to list everything you can see; on a large tenant, use a
filter, because some list resources call the API once per topic or application.

```terraform
# export.tfquery.hcl
list "axual_topic" "team_a" {
  provider = axual
  config {
    owners = "Team A" # group name or group ID
  }
}

list "axual_application" "team_a" {
  provider = axual
  config {
    owners = "Team A"
  }
}

list "axual_topic_config" "team_a" {
  provider = axual
  config {
    owners      = "Team A"
    environment = "dev" # environment short name, name or ID
  }
}
```

A `list` block returns at most 100 resources unless you set `limit`, for example `limit = 1000`.
When there are more, the provider warns `Found N axual_topic, returning the first 100` (with the
number and the resource type of that list).

## Step 3: run the query

```shell
terraform init
terraform query
```

Terraform prints one line per resource it found:

```text
list.axual_topic.team_a         id=b032a258b08047b0bc52a23e519fef2c   orders
list.axual_topic.team_a         id=c751693eb0104ae488ee9a2b9331c9d7   payments
list.axual_application.team_a   id=6a899c1e793a43e4a6efb087aca25e94   order-service
```

## Step 4: generate the configuration

```shell
terraform query -generate-config-out=generated.tf
```

`generated.tf` now has a `resource` block and an `import` block for every resource found. The
results come in a stable order, so a second export of the same resources gives each one the same
name, if no resource was added or removed in between. Terraform loads every `.tf` file in the
folder, so move `generated.tf` away (or write it to another folder) before you run
`terraform query` again.

```terraform
resource "axual_topic" "team_a_0" {
  provider         = axual
  name             = "orders"
  key_type         = "String"
  value_type       = "String"
  owners           = "9f12688e64d5417ab780fd104e9e9712"
  retention_policy = "delete"
  properties       = {}
  tags             = []
}

import {
  to       = axual_topic.team_a_0
  provider = axual
  identity = {
    id = "b032a258b08047b0bc52a23e519fef2c"
  }
}
```

## Step 5: review, then plan and apply

Rename the resources, replace IDs with references where you like (for example
`owners = data.axual_group.team_a.id`), and move the blocks into your own files. Then:

```shell
terraform plan
terraform apply
```

The plan shows the resources as `will be imported`. Nothing is created on the platform. A principal
and a deployment can also show an update the first time: the private key and `autostart` are stored
in the Terraform state only. A grant decision shows `+ decision` (and `+ reason` for `DENIED`) the
first time: an import doesn't read the decision from the grant, the configuration sets it.

An empty `masked_key_fields` or `masked_value_fields` of a topic config is left out of the export,
so fields masked later in Self-Service are kept. Masked fields that the topic config already has are
exported, and Terraform then owns them: the next apply removes a field masked later in Self-Service
unless you add it to the configuration too.

`axual_schema_masked_fields` returns only schemas that have at least one masked field. It reads the
fields of each schema with its own API call, so in a tenant with many schemas set the `schema`
filter. It also returns schemas of other owners: only the schema owner or `SCHEMA_ADMIN` can change
their masked fields.

## Things to know

- **Secrets are not exported.** Terraform leaves sensitive values out of generated configuration and
  writes `null # sensitive` instead. Fill them in before you apply:
  - `axual_application_principal`: `private_key`. The API never returns the private key, so the
    first apply stores it again; no new principal is created. The certificate (`principal`) is
    exported.
  - `axual_application_deployment`: `configs` (a connector's config). Until you fill it in, the plan
    warns and the apply stops with `Missing configs` before it changes anything, because applying
    `null` would remove it on the platform and stop the deployment. Stored connector secrets are
    not exported either: generated configuration has `secret_configs_wo = null # sensitive`. Fill it
    in, or the apply stops with `Missing secret_configs_wo` instead of deleting them.
    `definition` (KSML) and `sql_script` (Flink) are exported.
  - `axual_application_credential`: the password is never returned. A credential applied to another
    environment or installation is a new credential with a new password.
- **Schema versions**: Terraform writes a JSON body with `jsonencode(...)`, which changes only
  whitespace and key order. That is not a change: the plan keeps the stored body.
- **IDs belong to one installation.** Generated configuration refers to groups, environments and
  other resources by ID. To apply it in another environment, tenant or installation, replace the IDs
  with references or data sources first, and remove the `import` blocks.
- **After the import, Terraform manages these resources.** `terraform destroy`, or removing a block,
  deletes the resource on the platform. Removing an `axual_user` deletes the user, and Terraform
  cannot create it again. Removing an approval revokes the grant. Removing a deployment state stops
  the deployment. To stop managing a resource without deleting it, use a `removed` block with
  `lifecycle { destroy = false }`.
- **Generated configuration has no references**, so Terraform does not know the order between the
  resources and `terraform destroy` deletes them all at the same time. Platform Manager refuses some
  deletes until others are done, for example an environment that still has topics, or a principal of
  an application that has active grants or is deployed. Run `terraform destroy` again; a resource that
  another delete already removed counts as deleted. Replace IDs with references before you manage the
  set long term.
- **Users** cannot be created with Terraform. `axual_user` can be listed, but only to manage users
  that already exist.
- **Clusters**: Platform Manager never returns the broker private key or passwords, so add them to a
  generated `axual_cluster` before you apply it.
- **Kafka Connect clusters**: Platform Manager never returns the Vault `role_id` and `secret_id` and
  the Connect API `password`, so add them to a generated `axual_connect_cluster` before you apply it.
  Needs Platform Manager 16.0.0 or later.
- **Tenant settings**: the generated `axual_tenant_settings` sets every setting. Remove the ones that
  Terraform should not manage: a left-out setting keeps its value.
- **Access grants**: revoked and cancelled grants are left out, unless the `status` filter asks for
  them.
- **Browse permissions**: only topic configurations with at least one user or group with browse
  permission are listed. Topic configurations whose browse permissions you may not manage are left
  out, with one warning that names them.
- **Deployments** are generated with `autostart = false`, so an `axual_application_deployment_state`
  decides whether they run, and a change leaves a stopped deployment stopped.
- **Deployment states**: `terraform query` lists every deployment, but `-generate-config-out` writes
  only those that are `Running` or `Stopped`; the others are skipped with a warning. A resource that
  cannot be read is also skipped with a warning, so one broken resource does not stop the export.
- On an Instance with connector logging on, Platform Manager creates a topic `connector-logging-<application short name>`
  and a topic configuration for it by itself when a Connector is deployed, and removes the topic configuration when the
  deployment is deleted. A list can return them, for example topic configurations by `environment` or topics by `owners`.
  Do not manage them in your configuration.
- You only see what your user or service account may see in Self-Service.

## Filters

| List resource | Filters |
|---|---|
| `axual_cluster` | `name` |
| `axual_instance` | `name` |
| `axual_connect_cluster` | `name`, `instance` |
| `axual_tenant_settings` | none: it lists the tenant of the login |
| `axual_group` | `name` |
| `axual_user` | `email`, `role` |
| `axual_environment` | `name`, `owners` |
| `axual_application` | `name`, `short_name`, `owners`, `application_type` |
| `axual_topic` | `name`, `owners` |
| `axual_topic_config` | `topic`, `environment`, `owners` |
| `axual_topic_browse_permissions` | `topic`, `environment`, `owners` |
| `axual_schema_version` | `schema` |
| `axual_schema_masked_fields` | `schema` |
| `axual_application_principal` | `application`, `environment`, `owners` |
| `axual_application_credential` | `application`, `environment`, `owners` |
| `axual_application_access_grant` | `application`, `topic`, `environment`, `owners`, `access_type`, `status` |
| `axual_application_access_grant_decision` | `application`, `topic`, `environment`, `owners`, `access_type` |
| `axual_application_access_grant_approval` (deprecated) | `application`, `topic`, `environment`, `owners`, `access_type` |
| `axual_application_access_grant_rejection` (deprecated) | `application`, `topic`, `environment`, `owners`, `access_type` |
| `axual_application_deployment` | `application`, `environment`, `owners` |
| `axual_application_deployment_state` | `application`, `environment`, `owners` |

- `name`, `short_name` and `email` match when the value contains the text, ignoring case.
- `application_type = "FLINK_SQL"` needs Platform Manager 16.0.0 or later. Platform Manager 15.0.x
  refuses the value, and the list fails.
- `owners`, `environment`, `application` and `topic` take an ID or an exact name, with the same
  upper and lower case (an environment or application also by its short name).
- `owners` means the owner of the topic or application a resource belongs to. For
  `axual_application_access_grant_decision` (and the deprecated `_approval` and `_rejection`) it is
  the owner of the topic, the team that decides; for `axual_application_access_grant` it is the
  owner of the application.
- `axual_application_access_grant_decision` lists decided grants only: `decision = "APPROVED"` for an
  Approved grant, `decision = "DENIED"` with the platform's comment as `reason` for a Rejected or
  Revoked one. Pending and Cancelled grants are left out, so generated configuration never approves a
  request nobody reviewed. A grant the application team revoked itself is left out too: that isn't a
  decision of the topic team, and `DENIED` would reject the team's next request.
- When you set more than one filter, a resource must match all of them.

`axual_flink_cluster` and `axual_instance_cluster` have no list resource: they need an instance and
cluster ID. `axual_connect_cluster` has one: it reads every Instance-Cluster of the tenant.
`axual_ksml_runtime` has none yet.

## Importing a single resource by identity

Every resource except `axual_flink_cluster`, `axual_instance_cluster` and `axual_ksml_runtime` also
accepts an `identity` in an `import` block, as an alternative to `id`. The identity of
`axual_connect_cluster` has three attributes: `instance_id`, `cluster_id` and `id`.

```terraform
import {
  to = axual_topic.orders
  identity = {
    id = "b032a258b08047b0bc52a23e519fef2c"
  }
}
```

`axual_application_access_grant_decision` uses four identity attributes: `topic`, `environment`,
`access_type` and `application`. The deprecated `axual_application_access_grant_approval` and
`axual_application_access_grant_rejection` use `application_access_grant` as the identity attribute, `axual_topic_browse_permissions` uses
`topic_config`, and `axual_schema_masked_fields` uses `schema`, the same values they take as an import ID.
