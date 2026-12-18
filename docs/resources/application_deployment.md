# axual_application_deployment (Resource)

An Application Deployment stores the configuration an Application runs with on an Environment. Supported application types are `Connector`, `Ksml` and `FLINK_SQL`.


## Usage
- To see the required configuration parameters for each connect-plugin (`axual_application.application_class`), refer to the documentation: [Axual Connect Plugins Catalog](https://docs.axual.io/connect/Axual-Connect/connect-plugins-catalog/connect-plugins-catalog.html).
- With the default `autostart = true`, creating the `axual_application_deployment` resource automatically starts the application.
- With `autostart = false`, the resource only stores the deployment target and configs, the way the Self-Service UI does when a deployment target is confirmed: no principal, credential or grant has to exist yet, and nothing is started. Start and stop it with an [`axual_application_deployment_state`](application_deployment_state.md). This is required for a Connector on a registered Kafka Connect cluster (`target_id` set, Platform Manager 16.0.0 or later), on `MTLS` and `SASL_SCRAM` clusters alike. A legacy Axual Connect Connector works with both values. See the [Connector Application guide](../guides/connector-application.md).
- Updating the resource stops the application first (if it is running), applies the update, and starts it again, for every deployment type including **Connector** (a registered Kafka Connect cluster or legacy Axual Connect). With `autostart = false` it is started again only if it was running before the update. Exceptions:
  - a **FLINK_SQL** deployment is *resumed* rather than started, so it continues from its last checkpoint, and a change of `deployment_size` alone is stored without stopping the job at all - the running job keeps its current size, and the new one takes effect the next time the job is deployed.
  - a **Connector** without `configs` (and without `secret_configs_wo`) and a **KSML** deployment without `definition` are not started, because Platform Manager offers no START for them: the apply warns. With `autostart = false`, set its `axual_application_deployment_state` to `STOPPED` first (or remove it), or the next apply tries to start it and fails.
- To move a **Connector** from a Kafka Connect cluster back to legacy Axual Connect, set `target_id = "axualconnect-<instance short name>"`, the value the deployment reports for Axual Connect. Removing `target_id` from the configuration keeps the current target. A move in either direction resets the stopped connector on its old cluster first, so it is removed there; its consumer group offsets stay.
- To move a **KSML** deployment to another KSML runtime, change `target_id` to the id of that [`axual_ksml_runtime`](ksml_runtime.md). Terraform replaces the deployment: it deletes it, which removes the application from the old KSML runtime, including its state store, and creates it on the new one. Platform Manager refuses to move a KSML deployment in place once it was started. Removing `target_id` from the configuration keeps the current KSML runtime.
- Deleting the `axual_application_deployment` resource automatically stops the application (if it is running) before removing it.
- For more information about connector applications in Axual, refer to the documentation: [Managing Connector Applications](https://docs.axual.io/axual/2026.3/self-service/applications/connect/managing-connector-applications.html).
- Currently, a data source for `axual_application_deployment` is not supported.
- A deployment that was started blocks a new `short_name` of its application. See "Changing `short_name`" in [`axual_application`](application.md).

### Prerequisite: active Application Principal (Connector only, `autostart = true`)

The prerequisites below apply only with `autostart = true`. With `autostart = false` the deployment is created first and has no prerequisites; the [`axual_application_deployment_state`](application_deployment_state.md) that starts it depends on them instead.

For **Connector** applications, an active `axual_application_principal` must exist for the same application and environment before the deployment can be created. The provider performs a pre-flight check during `terraform apply` and returns a clear error if no active principal is found:

```
No active Application Principal found for application=<uid> environment=<uid>.
Activate one by setting `active = true` on the axual_application_principal resource for this application and environment,
or activate it manually via the Axual Self Service UI.
```

Activation options:

- **Same Terraform configuration:** set `active = true` on the `axual_application_principal` resource and apply it before (or together with) the deployment. See [`axual_application_principal`](application_principal.md) for activation semantics and the multi-principal certificate rotation flow.
- **Cross-repo setup:** when the principal is managed in a separate Terraform configuration (or activated manually via the UI), make sure activation has been applied before running `terraform apply` on the deployment. The provider does not auto-activate principals.

KSML deployments are unaffected - they allow one authentication (`axual_application_credential` or `axual_application_principal`) and do not require an active principal.

A **Connector** deployment whose `target_id` names a registered Kafka Connect cluster (see [`axual_connect_cluster`](../data-sources/connect_cluster.md)) only works with `autostart = false`. On an `MTLS` cluster it uses an `axual_application_principal`, and Platform Manager writes the principal's private key to the Connect cluster's Vault only when the deployment and its target already exist. On a `SASL_SCRAM` cluster it uses an `axual_application_credential`, which Platform Manager creates only for a deployment whose target is already stored. So create the deployment with `autostart = false`, give the principal or credential `application_deployment = axual_application_deployment.<name>.id`, and start it with an `axual_application_deployment_state`. With `autostart = true` the provider refuses it with `Kafka Connect cluster needs autostart = false`: in `terraform plan` when the application already exists, otherwise in `terraform apply`, before anything is created.

### Prerequisites: KSML

On a Platform Manager with KSML runtimes (see [Platform Manager version](#platform-manager-version)), a `Ksml` deployment runs on an [`axual_ksml_runtime`](ksml_runtime.md):

- A new deployment needs a `target_id` naming an `axual_ksml_runtime` of the environment's instance. Without it, Platform Manager refuses the deployment with "A `targetId` referring to a KSML runtime must be provided".
- The owner Group of the application must be in the `authorized_groups` of that KSML runtime, or Platform Manager refuses to create, update or start the deployment with `403 Forbidden`. `GET /applications/{id}/deployment-targets?environmentId={id}` lists the KSML runtimes; `eligible = false` means the Group may not use it.
- A deployment that existed before Platform Manager had KSML runtimes gets the KSML runtime of its instance in the upgrade. Without `target_id` in the configuration, the plan shows no change. A `target_id` set before the upgrade that is not that KSML runtime is replaced: set it to the new KSML runtime or remove it. A deployment whose instance had no KSML Provisioner gets no KSML runtime: set `target_id` before you change or start it.

### Prerequisites: FLINK_SQL

A `FLINK_SQL` deployment needs all of the following before it can be created. During `terraform apply` the provider checks `target_id`, and with `autostart = true` also the credential, and reports which one is missing.

- An `axual_application_credential` with `target = "KAFKA"` for the same application and environment. A Flink SQL job authenticates with SASL/SCRAM; an `axual_application_principal` cannot be used, and the platform refuses the deployment with "a Flink SQL application requires SASL/SCRAM Kafka credentials".
- A `target_id` naming an [`axual_flink_cluster`](flink_cluster.md) registered for the environment. From Platform Manager 17.0.0, the owner Group of the application must be in the `authorized_groups` of that Flink Cluster, or the platform refuses the deployment with `403 Forbidden`.
- An approved `axual_application_access_grant` for every topic the script reads or writes. With `generate_tables_sql = true` the table DDL is generated from those grants, so a topic without a grant has no table to select from or insert into — a job that writes needs a `PRODUCER` grant, not only a `CONSUMER` one.
- Flink must be enabled (Platform Manager 17.0.0: in the tenant runtime settings; before 17.0.0: on the instance), and the Flink Cluster's schema registries must be configured for a job over AVRO topics.

### Config values: `null` vs `""`

- `configs` values are sent to the API **exactly as written** — no transformation is applied.
- Once a deployment has `configs`, `definition` or `sql_script`, leaving it out gives a `Missing configs` warning in the plan (or `definition`, `sql_script`), and the apply stops with that error before it changes anything: an update would remove them and stop the deployment. Configuration generated by `terraform query` has `definition` and `sql_script`, but writes `configs = null # sensitive` and `secret_configs_wo = null # sensitive`: fill in both before you apply. To remove all configs, set `configs = {}` (Platform Manager 16.0.0 or later). A Connector without configs stays stopped. A replacement (`terraform apply -replace`) and `terraform destroy` still work.
- `null` is **not** a valid config value. Terraform does not allow `null` as a map element value, and the API rejects it; omit the key entirely if you do not want to set it.
- An empty string `""` **is** a valid config value and is sent as an empty string (not converted to `null`). It is the right value for configs that accept "no value".

### Secret configs: `secret_configs_wo`

`configs` is sensitive, so its values are hidden in `terraform plan`, but they are kept in the state. With Platform Manager 17.0.0 or later, put passwords, tokens and keys in `secret_configs_wo` instead. Platform Manager stores those values in the Connector Vault of the deployment's Kafka Connect cluster and reads them back as `*****`.

- **Requirements:** Terraform 1.11 or later (write-only attributes), Platform Manager 17.0.0 or later, and a Connector on a registered Kafka Connect cluster (`target_id` set). Legacy Axual Connect, KSML and FLINK_SQL deployments do not support secrets; The plan fails for a new secret on Axual Connect.
- **Never in the state:** the values are write-only, so they are not in the plan, the state or the provider log. `secret_config_keys` lists the secret keys, without values.
- **When values are sent:** on create, for a key added to the map, and for every key when `secret_configs_wo_version` changes. Otherwise the provider sends `*****`, and Platform Manager keeps the stored value. To rotate a secret, change its value and bump `secret_configs_wo_version`.
- **Removing a key** from `secret_configs_wo` deletes the secret from the Vault, and the plan warns which secrets it deletes. Leaving `secret_configs_wo` out of a configuration whose deployment stores secrets, as after an import or `terraform query`, gives a `Missing secret_configs_wo` warning in the plan instead, and the apply stops with that error before it changes anything; set the secrets, or set `secret_configs_wo = {}` to delete them. A replacement (`terraform apply -replace`) and `terraform destroy` still work.
- **One map per key:** a key set in both `configs` and `secret_configs_wo` fails the plan.
- **Checked in the plan:** a key Platform Manager sets or reads itself (such as `connector.class`, `topics`, `transforms` and `topic.creation.*`), and a value that is a config provider reference such as `${vault:path:key}` (in HCL written as `$${vault:path:key}`), fail the plan: Platform Manager refuses them as secrets.
- **No drift detection on values:** Terraform cannot compare a write-only value, so a secret changed outside Terraform (Self-Service UI or API) is not detected. A secret key added or removed outside Terraform is: it shows as a change of `secret_config_keys`.
- **Plain stays plain:** the provider always tells Platform Manager which keys are secrets, so a PASSWORD field of a plugin in `configs` stays a plain value. A key that was made a secret outside Terraform and is in `configs` is stored as a plain value again on the next apply.

#### Moving an existing secret out of `configs`

1. Move the key from `configs` to `secret_configs_wo`, and set `secret_configs_wo_version` (for example to `1`).
2. Run `terraform apply`. Platform Manager stores the value in the Vault, and the key leaves `configs` in the state.
3. Rotate the secret. Older state snapshots, such as earlier versions in a versioned remote backend, still hold the plain value.

### `access_grants`: start after the approval
- With `autostart = true` (the default), set `access_grants = [axual_application_access_grant_decision.<name>.grant_id]`, as in the example below. Terraform then creates the deployment after the decision. Before the start, the provider checks that each grant is a grant of this application and environment and is Approved; when one is not, the apply stops with an error that names the grant and its status, and nothing is started. See [the decision](application_access_grant_decision.md).
- Use the decision's `grant_id`, not `axual_application_access_grant.<name>.id`: only the decision's `grant_id` waits for the approval.
- With `autostart = false` the provider checks only that each grant is of this application and environment. Put `access_grants` on the [`axual_application_deployment_state`](application_deployment_state.md) instead (see the [Connector Application guide](../guides/connector-application.md)). A deployment with `access_grants`, and a principal or credential with `application_deployment` on that same deployment, is a cycle that Terraform refuses.
- We need the link because each connector plugin determines the topic names it should use in its own way, so the provider can't find the grants a connector needs.
- `access_grants` is not sent to the platform and not read back: it is empty after an import. A change of it is an in-place update that sends nothing. A configuration that uses `depends_on` on the decision keeps working; replace it with `access_grants`, and the first apply shows an in-place update that changes nothing on the platform.

## Platform Manager version

| Configuration | Platform Manager |
|---|---|
| A `Connector` on Axual Connect (no `target_id`), with `autostart = true` or `false` | 15.0.x or later |
| A `Ksml` deployment | 15.0.x or later. From 17.0.0 it needs `target_id`: a KSML runtime that the owner group of the application may deploy to |
| A change of `target_id` on a `Ksml` deployment (moves it to another KSML runtime) | 17.0.0 or later |
| A `Connector` whose `target_id` names a registered Kafka Connect cluster, and `target_version` | 16.0.0 or later |
| A `Connector` deployment without `configs` | 16.0.0 or later |
| A `FLINK_SQL` deployment (`sql_script`, `generate_tables_sql` and the other Flink attributes) | 16.0.0 or later |
| `secret_configs_wo` on a `Connector` on a registered Kafka Connect cluster | 17.0.0 or later |

With Platform Manager 15.0.x, use 15.0.6 or later. Older versions can fail to stop or delete many
Connector deployments at the same time. Terraform does 10 operations at a time by default; if you
cannot upgrade, run with `-parallelism=1`.

## Required Roles
- APPLICATION_ADMIN, or a member of the group that owns the application. When the tenant setting "only resource managers may update and deploy" is on (`only_resource_manager_can_update_and_deploy` of `axual_tenant_settings`), you must also be a resource manager of that group (set in Self-Service; the provider cannot set it).

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `application` (String) A valid Uid of an existing application
- `environment` (String) A valid Uid of an existing environment

### Optional

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `access_grants` (Set of String) The access grants this deployment needs, as `axual_application_access_grant_decision.<name>.grant_id`. Terraform then approves the grants before it starts the deployment, and stops the deployment before it revokes them. Before every start the provider checks that each grant is Approved and belongs to this application and environment, and fails without starting. With `autostart = false` only the application and environment are checked. A change is an in-place update. Not sent to the platform and not read back, so it is null after an import.
- `autostart` (Boolean) Whether this resource starts the deployment. Defaults to `true`: the deployment is created only after an approved `axual_application_access_grant` and an Application Principal or Credential exist, and it is started on create and after every update, unless it cannot start yet: a Connector without `configs` or a KSML deployment without `definition` stays stopped, and the apply warns. Set it to `false` to only store the deployment target and configs, the same way the Self-Service UI does when a deployment target is confirmed. The deployment is then created before the principal or credential and is not started; an `axual_application_deployment_state` resource starts and stops it. `false` is required for a Connector on a registered Kafka Connect cluster (`target_id` set), on MTLS and SASL_SCRAM clusters alike. A legacy Axual Connect Connector supports both values. With `false`, an update that has to stop the deployment starts it again only if it was running before. Changing only this value changes nothing on the platform.
- `configs` (Map of String, Sensitive) Connector config for Application Deployment. Required for Connector deployments. This field is Sensitive and will not be displayed in server log outputs when using Terraform commands, but its values are kept in the state: put secrets in `secret_configs_wo` instead (Platform Manager 17.0.0 or later). All available application plugin class names, plugin types and plugin configs are listed here in API- `GET: /api/connect_plugins?page=0&size=9999&sort=pluginClass` and in Axual Connect Docs: https://docs.axual.io/connect/Axual-Connect/connect-plugins-catalog/connect-plugins-catalog.html. Once set, it cannot be left out; use `{}` to remove all configs (Platform Manager 16.0.0 or later).
- `definition` (String) KSML definition for Application Deployment. A KSML deployment needs it to start. On Platform Manager 17.0.0 or later, a KSML deployment with a `target_id` can be created without it and get it in a later apply. Once set, it cannot be left out.
- `deployment_size` (String) The t-shirt size of the deployment. Optional for KSML and FLINK_SQL deployments; for FLINK_SQL it sizes the Flink TaskManager. The accepted sizes are configured per Platform Manager install (`axual.application-deployment.flink.deployment-sizes`, `...ksml.deployment-sizes`) and default to `XS`, `S`, `M`, `L` and `XL`, so your instance may accept a different set; the match is case-insensitive. Platform Manager lists them at `GET /application-deployments/deployment-sizes?type=KSML` (or `FLINK_SQL`). The provider does not check the value, so an unknown size is only rejected once the apply reaches the API. If not specified, the Platform Manager will assign a default value.
- `generate_tables_sql` (Boolean) For FLINK_SQL deployments, whether to auto-generate the `CREATE TABLE` statements for the topics referenced by `sql_script`. Optional for FLINK_SQL deployments; defaults to `false`.
- `restart_policy` (String) The restart policy for KSML applications. Valid values are 'on_exit' and 'never'. Optional for KSML deployments.
- `secret_configs_wo` (Map of String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Connector configs that Platform Manager stores as secrets in the Connector Vault of the deployment's Kafka Connect cluster. Write-only: the values never reach the plan or the state, so Terraform 1.11 or later is required. Terraform sends them on create, when a key is added, and when `secret_configs_wo_version` changes; otherwise it asks Platform Manager to keep the stored values. A secret changed outside Terraform is not detected. Removing a key deletes the secret. A key may not also be set in `configs`. Only for Connector deployments on a registered Kafka Connect cluster (`target_id` set), and needs Platform Manager 17.0.0 or later.
- `secret_configs_wo_version` (Number) Change this number to send the values of `secret_configs_wo` again, for example after rotating a secret. Without a change, Platform Manager keeps the stored values.
- `sql_script` (String) The user-authored Flink SQL script. Required for FLINK_SQL deployments. Each statement must be a `CREATE TEMPORARY TABLE` or an `INSERT INTO ... SELECT`; two or more top-level `INSERT INTO` statements must be wrapped in `BEGIN STATEMENT SET; ... END;`. With `generate_tables_sql = true` the platform generates the `CREATE TEMPORARY TABLE` statements from the application's approved topic access and the script carries only the `INSERT INTO ... SELECT`; with `false` you write the table DDL yourself. Kafka and schema registry connection options (`bootstrap.servers`, `properties.security.protocol`, `properties.sasl.*`, `ssl.*`, and the `avro-confluent` `url`/`basic-auth.*`/`bearer-auth.*` options) are injected by the platform and are rejected here, `connector` must stay `kafka` or `upsert-kafka`, and each side is declared with `key.format`/`value.format` rather than Flink's `format` shorthand. Once set, it cannot be left out.
- `target_id` (String) The id of the deployment target to deploy to. Required for FLINK_SQL deployments, where it must be the id of an `axual_flink_cluster` registered for the environment. From Platform Manager 17.0.0 it is also required for a new KSML deployment, where it must be the id of an `axual_ksml_runtime` that the owner group of the application may deploy to; leaving it out afterwards keeps the KSML runtime the deployment has. For a Connector, Platform Manager uses legacy Axual Connect if not specified. Changing this value replaces a FLINK_SQL or KSML Application Deployment. Before Platform Manager 17.0.0 the target of a FLINK_SQL deployment can only be set when it is created, and from 17.0.0 Platform Manager moves it only while it is undeployed. A KSML deployment is moved only while it is undeployed, and a started one is never undeployed again. For a Connector the target is updated in place. Available targets can be listed via `GET /applications/{applicationId}/deployment-targets?environmentId={environmentId}`.
- `target_version` (String) The plugin version to deploy on the deployment target named by `target_id`. Only meaningful for a Connector deployment targeting a registered Kafka Connect cluster; omit it for legacy Axual Connect and for other deployment types - for legacy Axual Connect this value is always overwritten on read with the actually-deployed plugin version, so setting it explicitly can produce a diff that never clears. Changing this value updates the deployment in place.

### Read-Only

- `id` (String) The ID of this resource.
- `secret_config_keys` (Set of String) The keys Platform Manager stores as secrets, the keys of `secret_configs_wo`. Only the key names, never the values.
- `type` (String) The type of application deployment. This is automatically set based on the application's type.

## Example Usage

```hcl
resource "axual_application_deployment" "connector_axual_application_deployment" {
  environment =  "09412f2ac3cb436598c68f5822ec3572"
  application = axual_application.connector_test_application.id
  configs = {
    "logger.name" = "tflogger",
    "throughput" = "10",
    "topic" = "tf-testing-source-1-2",
    "key.converter" = "StringConverter",
    "value.converter" = "StringConverter",
    "config.action.reload" = "restart",
    "tasks.max" = "1",
    "errors.log.include.messages" = "false",
    "errors.log.enable" = "false",
    "errors.retry.timeout" = "0",
    "errors.retry.delay.max.ms" = "60000",
    "errors.tolerance" = "none"
  }
  access_grants = [axual_application_access_grant_decision.connector_access-logsource-1.grant_id]
}
```

A Connector on a registered Kafka Connect cluster, with a secret kept out of the state:

```hcl
resource "axual_application_deployment" "jdbc_sink" {
  application    = axual_application.jdbc_sink.id
  environment    = axual_environment.dev.id
  target_id      = data.axual_connect_cluster.kc.id
  target_version = "10.8.0"
  autostart      = false
  configs = {
    "topics"          = "orders",
    "connection.url"  = "jdbc:postgresql://db.example.com:5432/orders",
    "connection.user" = "orders",
  }
  secret_configs_wo = {
    "connection.password" = var.orders_db_password
  }
  # Bump to send the secrets again, for example after rotating the password.
  secret_configs_wo_version = 1
}
```

For a full example which shows the capabilities of the latest Terraform provider, check https://github.com/Axual/terraform-provider-axual/tree/master/examples/axual.

## Import

Import is supported using the following syntax:

```shell
terraform import axual_application_deployment.<LOCAL NAME> <APPLICATION DEPLOYMENT UID>
terraform import axual_application_deployment.connector_axual_application_deployment 362f33655195493c9574fc18f5d9a701
```

A deployment can be imported in any state, running or not. `autostart` is not stored on the platform. It is imported as `false` for a deployment on a Kafka Connect cluster, and as `true` for the others. When the configuration has the other value, the next plan changes only `autostart`, which changes nothing on the platform. Secret configs are imported as their keys in `secret_config_keys`; `secret_configs_wo_version` is not stored on the platform, so a configuration that sets it plans one update that sends the secrets again.

In Terraform 1.12 or later, an `import` block can use `identity` instead of `id`:

```terraform
import {
  to = axual_application_deployment.example
  identity = {
    id = "b21cf1d63a55436391463cee3f56e393"
  }
}
```

<!-- schema generated by tfplugindocs -->
### Identity Schema

#### Required

- `id` (String) The ID used to import this resource.
