# Changelog

All notable changes to this project will be documented in this file.

## [3.4.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v3.4.0) - 2026-12-22
Upgrade the provider before you upgrade Platform Manager to 17.0.0: with an older provider, a Connector with a PASSWORD field in `configs` fails the apply on 17.0.0 (see "Fixed"). On Platform Manager 16.x, a configuration with an `axual_flink_cluster` now stops at the plan instead of failing at the apply; the `axual_flink_cluster` page says how to get unblocked.

### Added
* Link attributes that set the order of resources, so `depends_on` is no longer needed: `topic_config`, `application_principal` and `application_credential` on `axual_application_access_grant`, `topic_config` on `axual_application_access_grant_decision`, `application_deployment` on `axual_application_principal` and `axual_application_credential`, and `access_grants` on `axual_application_deployment` and `axual_application_deployment_state`. They are optional and not sent to Platform Manager. The provider checks that a link is of the same application, topic and environment: the plan for the links of grants, decisions, principals and credentials (the apply, when a value is known only then), and the apply for `access_grants`, where each grant must also be Approved before a start. Configurations with `depends_on` keep working; moving to links shows an in-place update that changes nothing (AXPD-12797)
* Errors of Platform Manager that mean "wrong order" (for example "Please provide authentication information for the application before requesting access" or "Cannot delete the last principal with active grants") now name the link attribute that fixes the order
* Data masking: `masked_key_fields` and `masked_value_fields` on `axual_topic_config`, and the `axual_schema_masked_fields` resource that sets the masked fields of a schema (import by schema ID). Leaving them out of a topic config keeps the fields masked in Self-Service, and `{}` removes them. The plan fails for masked fields without a schema version. A name that is not a field of any version of the schema fails the plan when the masked fields change; when the schema or schema version is only known at apply, it fails the apply, before anything is changed. A field that the schema masks strictly but the topic config does not gives a plan warning and fails the apply, before anything is changed, so `depends_on` can make both less strict in one apply. A failed read of the masked fields is a warning, and `terraform query` leaves empty masked fields out of the generated configuration (AXPD-12976)
* `terraform query` with `list "axual_schema_masked_fields"`, filter `schema`: it returns the schemas that have at least one masked field. `axual_schema_masked_fields` also accepts an `identity` (`schema`) in an `import` block (AXPD-13007)
* `confidentiality` and `integrity` on `axual_topic` and on the `axual_topic` data source, and the data sources `axual_confidentiality_level` and `axual_integrity_level` that find a level by name. Leaving them out keeps the levels the topic has, also levels set in Self-Service. The plan fails for a level ID that the tenant does not have, and for a new topic with a level while the tenant has data classification off (AXPD-12975)
* `axual_connect_cluster` resource: register, change and remove a Kafka Connect cluster on an Instance-Cluster (Platform Admin on Platform Manager 17.0.0 or later, Tenant Admin on 16.0.x). Import by `instance_id/cluster_id/id` or by name, and `terraform query` with `list "axual_connect_cluster"`. The Vault `role_id` and `secret_id` and the Connect API `password` are sensitive and never read back (AXPD-12854)
* `axual_tenant_settings` resource and `axual_tenant` data source: manage the settings of the tenant of the login, such as login methods, group management and the Connect, KSML and Flink switches (Platform Manager 17.0.0 or later). Only the settings in the configuration are managed, and destroy changes nothing (AXPD-12468)
* A plan warning for a change that Platform Manager refuses in place: the credential `application`, `environment` and `target`, the topic config `topic`, `environment` and `partitions`, any `axual_schema_version` field, and the `name`, types and schemas of a topic that has topic configs. The provider does not replace these by itself (AXPD-12883)
* `properties` of `axual_topic_config` accepts every key Platform Manager accepts; `flush.messages` and `flush.ms` need Platform Manager 17.0.0 or later (AXPD-12883)
* `color` of `axual_environment` accepts the 29 colors of the Self-Service UI; `#532cd` still works with a warning (AXPD-12883)
* `secret_configs_wo`, `secret_configs_wo_version` and `secret_config_keys` on `axual_application_deployment` (AXPD-12673). Platform Manager stores the values of `secret_configs_wo` as secrets in the Connector Vault, and they never reach the plan, the state or the provider log. Bump `secret_configs_wo_version` to send them again; removing a key deletes the secret, and the plan warns which secrets it deletes. A key in both `configs` and `secret_configs_wo`, a key Platform Manager sets or reads itself (such as `topics` or `transforms`), a config provider reference as a secret value, and a new secret on Axual Connect fail the plan. `configs` stays sensitive. A configuration without `secret_configs_wo` for a deployment that stores secrets (for example after an import) gives a plan warning, and the apply stops before it deletes them; `secret_configs_wo = {}` deletes them on purpose. Needs Terraform 1.11 or later, Platform Manager 17.0.0 or later and a Connector on a registered Kafka Connect cluster. To move a secret out of `configs`, move its key to `secret_configs_wo`, apply, and rotate the secret: older state snapshots still hold it
* The front page lists the Platform Manager features the provider cannot manage yet, under "Limitations"
* `managers` on the `axual_group` data source, and `viewers` on the `axual_topic`, `axual_application` and `axual_environment` data sources, so a data source shows the same lists as its resource. An empty list is `[]`, not null (AXPD-9556)
* With `TF_LOG` set to `WARN`, `INFO`, `DEBUG` or `TRACE`, the provider logs each call to a Platform Manager endpoint that is deprecated (AXPD-12876)
* `axual_ksml_runtime`: register one or more KSML runtimes on an Instance-Cluster, with `owners` and `authorized_groups` (Platform Manager 17.0.0 or later). With no authorized Groups, no Group can deploy, the owner included. Registering and deleting one, and changing its owner, description, url or schema registries, needs a Platform Admin (AXPD-12876)

### Fixed
* A Connector `axual_application_deployment` whose configs are all removed with `configs = {}` is updated and stays stopped: the apply warns. Before, the apply tried to start it and failed with "the API does not offer a START or RESUME action"
* A KSML `axual_application_deployment` with a `target_id` and no `definition` is created on Platform Manager 17.0.0 or later, and the definition can be added in a later apply. It is not started until the definition is set: the apply warns. Before, the apply failed with "Provider produced inconsistent result after apply"
* A changed `target_id` replaces a KSML `axual_application_deployment`. Before, the apply failed on Platform Manager 17.0.0 or later with "The KSML runtime of a KSML application deployment can only be changed while it is undeployed"
* `axual_application_deployment` and `axual_application_deployment_state`: while another action on the deployment still runs, Platform Manager answers `409`. START, STOP, update, delete and the RESET on destroy of `axual_application_deployment_state` now try again every 5 seconds, for up to 3 minutes; a client timeout or a `504` counts the same. Before, a START that took more than 30 seconds made the apply or destroy fail with `409`. The error of a START or a Flink SQL delete that still fails no longer starts with "after N attempts" (AXPD-13028)
* `axual_schema_version`: a PROTOBUF body read from a `.proto` file that ends with a newline no longer shows a change in every plan (and no longer fails the apply with "API does not allow update of schema version"). Platform Manager drops that newline; whitespace at the start and end of a body now does not count
* Documentation fixes found by testing every example and guide against Platform Manager master, 16.0.5 and 15.0.11
* A member of the owner Group can change `authorized_groups` of an `axual_flink_cluster`. Before, every update sent `api_token`, which only a Platform Admin may change (AXPD-12876)
* `axual_application_deployment_state`: when the destroy cannot reset a `Failed` connector, the warning says to restart the connector and reset it in the Self-Service UI, and no longer claims that no Platform Manager offers RESET for it. The page says that from Platform Manager 17.0.0 a STOP deletes a `Failed` connector, so `current_state` is then `Undeployed`
* `axual_application_principal`: when the create of a principal succeeds but a later step fails (for example the activation of a Connector principal), the principal is now saved to state, and the next apply replaces it. Before, it stayed on Platform Manager without state, and the next apply failed with a "duplicate principal" error
* A `422` answer of Platform Manager now shows its message, for example why a Kafka Connect cluster was refused. Before, the error said only `unprocessable entity` (AXPD-12854)
* An `axual_user` update sends the roles only when they change, so a user without TENANT_ADMIN can change their own user (AXPD-12883)
* Removing `key_schema_version` or `value_schema_version` from an `axual_topic_config` gives a plan warning and a clear error at apply, instead of "Provider produced inconsistent result after apply". A `-replace` of the topic config and `terraform destroy` still work (AXPD-12883)
* A change of `topic_config` replaces `axual_topic_browse_permissions`; before, the permissions stayed on the old topic config (AXPD-12883)
* `api = "APICURIO_V2"` on `axual_instance_cluster` fails in the plan; Platform Manager 17.0.0 refuses it (AXPD-12883)
* Documentation fixes: the importing guide no longer removes roles and members, the user page warns that destroy deletes the user, the front page example works as a service account, and pages say which Platform Manager version a feature needs (AXPD-12883)
* A connector config that Platform Manager 17.0.0 stores as a secret no longer breaks the apply (AXPD-12673). Upgrade the provider before you upgrade Platform Manager to 17.0.0: with an older provider, a Connector with a PASSWORD field in `configs` fails with "Provider produced inconsistent result after apply", and the next plan replaces the deployment
* `terraform destroy` no longer fails with `403` when it deletes an `axual_environment` at the same time as an application or topics that use it. The environment delete now retries a lost lock, like the application delete. All requests that already retry a conflict now also retry a database deadlock or lock wait timeout (AXPD-12798, AXPD-12837)
* `terraform plan` no longer fails with `400 ... converted to null` after an `axual_environment` or `axual_schema_version` was deleted outside Terraform, for example in Self-Service. It is removed from the state, and the plan creates it again (AXPD-12855)
* Creating or changing an `axual_flink_cluster` on a Platform Manager older than 17.0.0 now fails in the plan, not in the apply, and the whole plan stops. On Platform Manager 16.x this happens on every plan of a configuration with an `axual_flink_cluster`; the `axual_flink_cluster` page says how to get unblocked. Destroying one still works
* The docs and the version check errors name the next Platform Manager release 17.0.0 everywhere. Before, some pages said 16.1.0 for the same release (infinite retention, Strimzi, the schema registry `api` and `client_endpoints`, IAM-managed groups)
* When a version check cannot read the Platform Manager version, the error says so (`Cannot check the Platform Manager version for ...`) instead of saying that Platform Manager is too old
* A data source that finds nothing now says `Resource Not Found` and names the value it looked for, for example `No Application resources found with short_name 'payments'`. Before, `axual_application` showed `Client Error ... got error: resource not found`, `axual_environment` by `short_name` showed an empty name, and `axual_instance`, `axual_cluster` and `axual_schema_version` showed `Client Error` or did not name the value (AXPD-9556)
* The guide `IDE support (IntelliJ)` (renamed from `Custom JSON Schema`) works with current IntelliJ versions: it shows the built-in action `Terraform Tools > Generate Providers Metadata`, and says that the global metadata file is read only when `Use Global metadata` is switched on in the Advanced Settings (AXPD-12853)
* The guide `Declarative Multi-Repo Gitops Setup`, the index page and the README say that the admin team also manages instances and clusters (`axual_instance`, `axual_cluster`, `axual_instance_cluster`, `axual_flink_cluster`)
* The data source pages of the documentation list every attribute with its type, generated from the schema like the resource pages. Before, they were written by hand, badly formatted and missed attributes (AXPD-9556)

### Changed
* The `axual_application` docs explain that Platform Manager 17.0.0 or later refuses a new `owners` while a deployment of the application targets a Kafka Connect cluster, KSML runtime or Flink cluster that does not authorize the new Group, and how `depends_on` authorizes the Group and changes the owner in one apply (AXPD-13174)
* On Platform Manager 17.0.0 or later, `axual_flink_cluster`, `axual_connect_cluster`, its data source and its list resource no longer call the Flink Cluster and Kafka Connect endpoints that 17.0.0 deprecates. Configuration and state stay as they are (AXPD-12876)
* The docs name the roles of Platform Manager 17.0.0 for `axual_flink_cluster` and `axual_connect_cluster`: only a Platform Admin registers, changes or deletes one, and members of the owner Group change only the authorized Groups (AXPD-12876)
* The docs, guides and examples use the link attributes instead of `depends_on` for grants, decisions, principals, credentials, deployments and deployment states. The examples no longer have `depends_on` from a topic to its environment
* The `axual_instance` warning for `connect_enabled` and `flink_enabled` names the new `axual_tenant_settings` attributes. The docs no longer say to change tenant settings in the UI (AXPD-12468)
* Leaving out `configs`, `definition` or `sql_script` of an `axual_application_deployment` that has them gives a plan warning, and the apply stops with `Missing configs` (or `definition`, `sql_script`) before it changes anything. Before, the plan stopped, which also blocked `terraform apply -replace` and `terraform destroy` (AXPD-12883)
* A Connector deployment now always tells Platform Manager which configs are secrets, so a plugin's PASSWORD field in `configs` stays a plain value, and a key made a secret outside Terraform that is still in `configs` is stored as a plain value again on the next apply (AXPD-12673)
* The `axual_schema_version` data source warns when `owners` is set. It never filtered anything: the data source always reads the owner of the schema. Remove `owners` from the data source block (AXPD-9556)
* On Platform Manager 17.0.0 or later, a new `axual_application_deployment` of a `Ksml` application needs `target_id`, the id of an `axual_ksml_runtime`, and the owner Group of the application must be authorized on that KSML runtime. An existing deployment keeps the KSML runtime Platform Manager assigned it when it was upgraded: a configuration without `target_id` plans no change (AXPD-12876)

## [3.3.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v3.3.0) - 2026-11-24
This release has three breaking changes, marked **Breaking** under "Changed": `axual_flink_cluster` needs Platform Manager 17.0.0, `owners` is required on `axual_flink_cluster`, and a group that is linked to an IAM group fails the plan when the configuration sets `members` or `managers`. Read them before you upgrade from 3.2.x.

### Added
* `owners` and `authorized_groups` on `axual_flink_cluster` (Platform Manager 17.0.0 or later). `owners` is the Group that manages the Flink Cluster. `authorized_groups` lists the Groups that may deploy Flink SQL applications to it: with no authorized Groups, no Group can deploy, the owner included. Leave `authorized_groups` out to keep the Groups the Flink Cluster has; `authorized_groups = []` removes all of them
* `tags` on `axual_topic` and the `axual_topic` data source: the topic tags shown in the Self-Service UI. Leaving out `tags` keeps the tags the topic has; `tags = []` removes them ([#177](https://github.com/Axual/terraform-provider-axual/issues/177))
* Import by name instead of ID: `name:<name>` for `axual_topic`, `axual_environment`, `axual_application` and `axual_group`, `email:<email address>` for `axual_user`, and `name:<topic name>/<environment short name>` for `axual_topic_config`, for example `terraform import axual_topic.payments name:payments`. Works in `import` blocks too ([#114](https://github.com/Axual/terraform-provider-axual/issues/114))
* `terraform query` support (Terraform 1.14 or newer): list resources with filters, so `terraform query -generate-config-out` writes `resource` and `import` blocks for resources that already exist. Not for `axual_flink_cluster` and `axual_instance_cluster`. The access grant list leaves out revoked and cancelled grants unless its `status` filter asks for them
* `iam_reference` on `axual_group` and its data source: link a group to a group in your identity system. Add it to link. Leaving it out keeps the link the group has, and `iam_reference = ""` unlinks, like `tags` and `roles`. `members` and `managers` are refused for a linked group. Needs IAM group management in the tenant settings (AXPD-12492)
* Resource identity for every resource except `axual_flink_cluster` and `axual_instance_cluster`, so an `import` block can use `identity` instead of `id`
* Guides: `Quick start: export your resources with terraform query` and `Exporting existing resources with terraform query`, and an example in `examples/terraform-query`
* `retention_time = -1` on `axual_topic_config`: infinite retention, so messages are never deleted. Needs Platform Manager 16.1.0 or later; with an older one, the plan fails
* `axual_application_access_grant_decision`: the topic team's standing decision about one application's access to a topic. `APPROVED` approves every request from the application, now and later; `DENIED` (with a `reason`) rejects or revokes. It finds the grant itself by application name or UID, topic, environment and access type, also before the request exists; in a single repository, set `grant_id` instead. A decision by name stays with the application it first matched: a deleted and re-created application is approved only after `application` is set to its new UID. Removing the block revokes an Approved grant, like removing an approval did; `revoke_on_destroy = false` only stops managing it. See the guide "Managing application access to topics" (AXPD-12412)
* Existing `_approval` and `_rejection` blocks move to the decision with a `moved` block (Terraform 1.8 or later), with no diff. A plan that deletes an approval and adds a decision for the same grant without `moved` fails instead of revoking the grant; so does a renamed `for_each` key without `moved` (AXPD-12412)
* A list resource for the decision, so `terraform query` can export existing decisions (AXPD-12412)
* `request_again`, `decision_reason`, `decided_at` and `decided_by` on `axual_application_access_grant`, and the decision fields on its data source: the application team sees the answer and asks again by changing `request_again` (AXPD-12412)
* `axual_application_access_grants` data source: lists grants, for example the open requests on a topic (AXPD-12412)
* Guide: `IAM-managed groups`, how to link a group to a group in your identity system with `iam_reference`, and how service accounts work with such groups (AXPD-12492)
* `axual_cluster`: register a Kafka cluster with Platform Manager, with its broker connection and credentials, topic patterns and SSL principal mode. The broker private key and passwords are sent, never read back. Also a list resource and import by `name:` (AXPD-10169)
* `axual_cluster` data source: look up a Cluster by name (AXPD-10169)
* `axual_instance`: manage an Instance, its Clusters, authentication methods, CA certificates and settings such as `granular_browse_permission`. Also a list resource and import by `name:` (AXPD-9322)
* `axual_instance_cluster`: the schema registry of a Cluster in an Instance, Apicurio or Confluent (AXPD-10170)
* `api` and `client_endpoints` on `axual_instance_cluster`: the API of the registry, and the registry URLs applications use, with `used_by` `MANAGED_APPS` or `ALL_APPS`. Needs Platform Manager 16.1.0 or later; with an older one, the plan fails when they are set. Platform Manager 17.0.0 refuses `api = "APICURIO_V2"` and changes a stored `APICURIO_V2` to `APICURIO_V3`: set `api = "APICURIO_V3"`, or leave `api` out, before you upgrade Platform Manager (AXPD-10170)

### Changed
* **Breaking:** `axual_flink_cluster` needs Platform Manager 17.0.0 or later. 3.2.x worked with Platform Manager 16.0.0. Stay on 3.2.x for a Flink Cluster on Platform Manager 16.x
* **Breaking:** `owners` is required on `axual_flink_cluster`, and a changed `name` now replaces the Flink Cluster instead of renaming it, because Platform Manager does not allow renaming. Add `owners`, and `authorized_groups` with the Group of every application that deploys to the Flink Cluster, before you upgrade: an `axual_application_deployment` of a `FLINK_SQL` application is refused with `403 Forbidden` when its application owner Group is not authorized on the Flink Cluster
* **Breaking:** a group that is linked to an IAM group outside Terraform (for example in Self-Service) now fails the plan when the configuration sets `members` or `managers`. Before, such a configuration planned and applied. Remove `members` and `managers`, or set `iam_reference = ""` to make the group Axual-managed again (AXPD-12492)
* More than one `axual_flink_cluster` can be registered per Instance-Cluster (Platform Manager 17.0.0 or later)
* The `axual_application_access_grant` and `axual_application_access_grants` data sources, `axual_application_access_grant_decision`, the grant list resources (`terraform query`) and the grant check of `axual_application_deployment` use the faster grant search of Platform Manager 17.0.0 (`findSummariesByAttributes`). Older Platform Manager versions keep using `findByAttributes` (AXPD-11328)
* Leaving out `roles` on an `axual_user` now keeps the roles the user has. Only `roles = []` removes them
* Changing `application`, `topic`, `environment` or `access_type` of an `axual_application_access_grant` fails in the plan instead of at apply (AXPD-12412)
* Upgrading from `axual_application_access_grant_approval`: a `moved` block keeps today's behaviour (removing the moved decision revokes), with no diff. Removing an approval now warns that it revokes the grant (AXPD-12412)
* Upgrading from `axual_application_access_grant_approval` on an instance with self-approval disabled: the decision approves only when the platform offers approve to the signed-in user, so it doesn't approve a request this user made itself, while the approval resource did. With `grant_id`, creating the decision then fails, as it does on a Rejected or Revoked grant, so a deployment with `depends_on` on the decision isn't created; an existing decision and the lookup attributes (multi-repo) only warn (AXPD-12412)
* Approvals, rejects, revokes and cancels of access grants run at most 4 at a time, to protect Platform Manager. No `-parallelism` is needed for an apply that acts on many grants (AXPD-12412)
* The `axual_application_access_grants` data source matches `application` by name ignoring case, as Platform Manager does (AXPD-12412)
* The access guides describe the platform correctly: Rejected, Revoked and Cancelled grants are closed, not final; a new request reopens the same grant (AXPD-12412)
* A plan that leaves out `configs`, `definition` or `sql_script` of an `axual_application_deployment` that has them stops with `Missing configs` (or `definition`, `sql_script`), unless the application or environment changes. `configs = {}` removes all configs (Platform Manager 16.0.0 or later). Before, the apply removed them and stopped the deployment
* `axual_application_credential` warns when Platform Manager replaced its credential with a new one of the same username, for example when the Schema Registry credential is created again in the Self-Service UI or through the API. The state follows the new credential, as before. The warning says that the password in the state no longer works, and comes back on every plan until the credential is replaced (AXPD-10169)
* Built with Go 1.26.11. The Go modules `golang.org/x/crypto`, `golang.org/x/net`, `golang.org/x/oauth2` and `google.golang.org/grpc` are updated to versions without known vulnerabilities
* When Platform Manager refuses a new `short_name` of an `axual_application` because the application has principals, credentials or deployments, the error now says how to change it in one apply: `replace_triggered_by` on those resources. The `axual_application` page explains it ([#206](https://github.com/Axual/terraform-provider-axual/issues/206))

### Deprecated
* `axual_application_access_grant_approval` and `axual_application_access_grant_rejection`: use `axual_application_access_grant_decision` (AXPD-12412)

### Fixed
* An `axual_flink_cluster` whose Instance or Cluster was deleted is removed from the state, instead of failing the plan
* 32-bit builds (386 and arm) handle a `retention_time` above 2147483647 (about 25 days) on `axual_topic_config` and `axual_environment`. Before, the apply could set a shorter retention and then fail, and reading such a value failed
* `principal` of `axual_application_principal`, and `definition` and `sql_script` of `axual_application_deployment`, are no longer sensitive. `terraform query -generate-config-out` now writes them. `private_key` and `configs` stay sensitive. After the upgrade, the first plan shows an in-place update for each `axual_application_principal` and `axual_application_deployment`, with the note that the value is no longer marked as sensitive. Applying it makes no API call and does not restart a deployment. `terraform plan -detailed-exitcode` returns `2` once (AXPD-12611)
* A STOP that fails with a `5xx` (for example while the Connect worker rebalances) is retried, like START. It is not sent again once the deployment has stopped
* An `axual_application_deployment` deleted outside Terraform no longer breaks `plan` and `destroy` with `no application deployment found`; it is removed from the state and planned again
* `roles = []` on an `axual_user` removes all roles instead of failing with `Required request body is missing` (AXPD-9562)
* A Connector that is not on Kafka Connect, which Platform Manager now reports as `Undeployed` instead of `Undefined`, counts as stopped when an `axual_application_deployment` waits for it to stop before an update or delete
* A deployment status read retries a `5xx` for up to 2 minutes, for example right after the Kafka Connect workers restart. A `plan` can wait that long when a Connect cluster does not answer
* Destroy no longer fails when a resource is already gone, for example removed by another resource in the same destroy. A delete that gets `409 Could not commit changes` is retried
* Destroying the `axual_application_deployment_state` of a `Failed` connector now warns at once when Platform Manager cannot reset it, and says how to fix it
* An `axual_application_deployment_state` whose start fails after Platform Manager accepted it is kept in the state as tainted, so `terraform destroy` stops the deployment and the next `apply` replaces it. Before, the resource was lost and destroying the principal failed with `Application is currently deployed`
* An `axual_application_deployment_state` of a `FLINK_SQL` deployment waits up to 5 minutes for its job to run, not 90 seconds. Ververica first brings up a cluster for the job
* An `axual_application_deployment` on a Kafka Connect cluster is imported with `autostart = false`. Before, the next apply failed with `Kafka Connect cluster needs autostart = false`
* An `axual_schema_version` `body` that differs from the stored body only in JSON whitespace or key order is not a change any more. Before, the apply failed with `API does not allow update of schema version`
* An `axual_topic_browse_permissions` whose topic configuration was deleted is removed from the state, and its destroy skips users and groups that were deleted meanwhile. Before, plan and destroy failed
* An `axual_application_credential` of a Schema Registry that uses OAuth, imported or exported with `terraform query`, now gets `target = "SCHEMA_REGISTRY"` instead of `"KAFKA"`, so destroying it deletes it. A configuration that sets `target = "KAFKA"` for such a credential must change it to `"SCHEMA_REGISTRY"`
* A `retention_time` above 160704000000 (5 years) on `axual_topic_config` fails at plan. Before, the apply failed, and Platform Manager before 16.1.0 had already set the value on the topic
* `axual_application_deployment` no longer writes the connector `configs` to the Terraform log. Before, a log at `INFO` level or lower showed the values (all releases with Connector support), and they can hold passwords although `configs` is sensitive. The log now shows the config keys only
* An `axual_application_access_grant_decision` that names its application by UID (`application = axual_application.<name>.id`) no longer fails with `Provider produced inconsistent final plan` when the same apply replaces the application. The decision is updated in place and decides on the new application's grant in that apply when it depends on the grant (`depends_on`); its `id` and identity follow the new UID

## [3.2.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v3.2.0) - 2026-10-08
### Added
* Service account authentication with a client ID and secret: `client_id` and `client_secret`, or the `AXUAL_CLIENT_ID` and `AXUAL_CLIENT_SECRET` environment variables
* Federated service account authentication, which sends no secret at all: `oidc_token` and `oidc_token_file`, or the `AXUAL_OIDC_TOKEN` and `AXUAL_OIDC_TOKEN_FILE` environment variables. `oidc_token_file` is read again on every token renewal, so a rotated assertion is picked up automatically
* Guide: `Service account authentication`, covering both modes and migrating off username and password
* The provider now verifies its credentials while configuring, so bad credentials fail at the start of a plan instead of partway through an apply
* A member or manager of an `axual_group` may now be a service account as well as a user, on Platform Manager 16.0.0 or later. Adding a service account to a group requires Tenant Admin, and a manager must also be a member
* The `axual_connect_cluster` data source, to look up a registered Kafka Connect cluster by id or by name
* `target_id` on `axual_application_deployment` (Platform Manager 16.0.0 or later): the deployment target. Changing it updates a Connector or KSML deployment in place; a `FLINK_SQL` deployment is replaced
* `target_version` on `axual_application_deployment`, the plugin version to deploy for a Connector targeting a registered Kafka Connect cluster
* The `axual_application_deployment_state` resource: the desired state (`RUNNING` or `STOPPED`) of an Application Deployment. It starts, stops or restarts the deployment to match, shows a deployment stopped outside Terraform or failed as a change in the next plan, exposes the live status as `current_state`, and stops and resets the deployment on destroy. It can be imported by the deployment's Uid
* `autostart` on `axual_application_deployment`, default `true`. With `false` the deployment only stores its target and configs, like the Self-Service UI does, and is created before the principal, credential and access grant; an `axual_application_deployment_state` starts it. This is the order the Connector Application guide now recommends
* Connector deployments on a registered Kafka Connect cluster (Platform Manager 16.0.0 or later), on `MTLS` and `SASL_SCRAM` clusters: the deployment with `autostart = false`, then its `axual_application_principal` or `axual_application_credential`, then the grant, then an `axual_application_deployment_state`. With `autostart = true` such a deployment is refused with a message that explains this order. Legacy Axual Connect works with both `autostart` values
* Examples in `examples/connector-application` for AC+TLS with and without `autostart`, KC+TLS and KC+SASL
* Support for Flink Cluster as `axual_flink_cluster`, including its `schema_registries`
* Support for Axual-managed `FLINK_SQL` Application
* A size-only change of a `FLINK_SQL` Application Deployment is stored without redeploying the job.
  The new size takes effect the next time the job is deployed

### Changed
* A Connector deployment whose `target_id` names a registered Kafka Connect cluster needs `autostart = false`; otherwise it is refused with `Kafka Connect cluster needs autostart = false`. `terraform plan` reports this when the application already exists, otherwise `terraform apply` does, before anything is created
* `axual_group` sends each member and manager as a bare uid and lets Platform Manager resolve whether it names a user or a service account. Nothing changes for existing configurations; it removes the per-member API call that resolving them in the provider would have cost
* The authentication method is determined by which credentials are supplied. Supplying a service account credential takes precedence over `username` and `password`, which are ignored with a warning naming them - a leftover `AXUAL_AUTH_PASSWORD` will not break a pipeline that has moved to a service account
* The provider no longer disables TLS certificate verification process-wide. It now uses its own HTTP transport, leaving `http.DefaultTransport` untouched. Certificate verification behaviour for the provider's own requests is unchanged
* A Connector deployment is now updated in place instead of being replaced when its config changes
* An `axual_application_deployment` can be imported in any state, not only while it is running

### Deprecated
* `username` and `password` authentication. Use a service account instead
* `clientid`, replaced by `client_id`. Both are accepted; setting them to different values is an error
* `authmode` and `audience`. Neither has any effect

### Removed
* The `auth0` authentication mode. `authmode = "auth0"` now reports a clear error

### Fixed
* Rotating the certificate of an `axual_application_principal` no longer fails with "Provider produced inconsistent final plan" when the new certificate is only known at apply, for example when it comes from a module output or another resource ([#175](https://github.com/Axual/terraform-provider-axual/issues/175))
* Importing an `axual_application_credential` with an id that does not exist now reports "Application Credential Not Found" instead of a raw internal error message
* `terraform import` on an `axual_application_principal`, followed by `terraform apply` with the same certificate, no longer triggers a certificate rotation (create new, delete old)
* The error for a refused `axual_application_credential` delete now says "credential" instead of "principal"
* Create a Connector Application Deployment without `configs` (Platform Manager 16.0.0 or later)
* Wait for a deployment to stop before updating it
* Retry the delete of an `axual_application` that the API rejects with a transient commit conflict
  after an access grant was revoked moments earlier (AXPD-12049)
* Treat a failed Connector or KSML Application Deployment as stopped, so a destroy no longer waits
  out the full stop budget first
* Stop a deployment the status endpoint reports as running even when it advertises no actions
* Fix five `go vet` findings in `resource_schema_version.go`, `resource_topic_config.go` and
  `resource_user.go`, so `go test ./internal/provider/` runs with vet enabled

## [3.1.1](https://github.com/Axual/terraform-provider-axual/releases/tag/v3.1.1) - 2026-09-22
### Fixed
* `axual_schema_version` data source: fix looking up any schema version other than the latest
  one, which failed with "Schema version matching the name you requested was not found" even
  though the version existed

## [3.1.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v3.1.0) - 2026-06-30
### Added
* Allow rotating a Connector's `axual_application_principal`

### Fixed
* Retrieve an **Instance** using `findByName` or `findByShortName` endpoints instead of `findByAttributes`
* Read `axual_application_access_grant` using the `GET /application_access_grants/{uid}` endpoint instead of the `findByAttributes` search

## [3.0.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v3.0.0) - 2026-03-24
### Added
* Import support for `axual_application_principal`
* Import support for `axual_application_credential`
* Import support for `axual_topic_browse_permissions`
* User creation via Terraform is no longer supported.
* Removed `bootstrapServers` field references as the field has been removed from the `/clusters` API endpoints

### Changed
* Updated `axual_user` resource documentation to reflect the removal of user creation capability
* Removed unused API response fields across multiple data structures for improved maintainability

### Fixed
* Fix `axual_environment` import limitation

## [2.9.1](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.9.1) - 2026-01-18
### Fixed
* Fixed the compatibility matrix
* Fixed documentation about grants, clarifying that terraform plan does not automatically refresh the state.

## [2.9.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.9.0) - 2026-01-18
### Added
* Import support for `axual_application_access_grant` resource
* Import support for `axual_application_access_grant_approval` resource
* Import support for `axual_application_access_grant_rejection` resource
* Creating an `axual_application_access_grant_approval` in environment with automatic authorization issuer is not required.
* Grant Delete now handles terminal states (Revoked, Rejected, Cancelled) gracefully - just removes from state

### Changed
* Updated "Managing application access to topics" guide with import instructions and auto-revoke documentation
* Updated resource documentation for all three grant-related resources

### Fixed
* Grant Delete no longer fails with "Please Revoke first" error - approved grants are auto-revoked
* Approval and Rejection Read functions now properly handle NotFoundError and status changes

## [2.8.2](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.8.2) - 2026-01-06
* Fix Application Access Grant failing to update when status is "Approved"
* Fix Application Deployment state not being saved when START operation times out
* Add retry logic for deployment START operation to handle transient failures
* Increase HTTP client timeout from 10s to 30s
* Rewrite "Managing application access to topics" guide

## [2.8.1](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.8.1) - 2026-01-02
### Added
* Fix for issues: https://github.com/Axual/terraform-provider-axual/issues/133
* New guide for schemas
* Rewrote the guide for data sources
* Fix CHANGELOG.md
* Fix test against PM 12.0.0

## [2.8.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.8.0) - 2025-12-23
### Added
* Support for Axual-managed `KSML` Application

## [2.7.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.7.0) - 2025-11-04

### Added
* Support for **Protobuf** and **JSON Schema** types in `axual_schema_version` resource
* Support for **Kafka Streams**, **Pyton**, **KSML** and **Other** application types in `axual_application` resource

## [2.6.1](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.6.1) - 2025-10-08
* Refactor documentation to separate user and developer audiences

## [2.6.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.6.0) - 2025-10-02
* Add User data source
* Guide for JSON schema
* Added support for searching by shortName in Instance, Environment, Application Data Sources.
* Removed trial guide
* Added Support for importing Application Deployment
* Retrieve an application using `findByName` or `findByShortName` endpoints instead of `findByAttributes`
* Fixed `axual_topic_config` to allow in-place updates of `key_schema_version` and `value_schema_version` fields instead of forcing resource replacement
* Added boolean `force` attribute to `axual_topic_config` resource to force updates with incompatible schema version changes

## [2.5.6](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.5.6) - 2025-06-06
* Add User data source
* Guide for JSON schema
* Removed trial guide

## [2.5.5](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.5.5) - 2025-03-07
* Removed unused method for `/groups/{uid}/members/{uid}`
* Auth0 authentication support for Axual Trial Environment

## [2.5.4](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.5.4) - 2025-02-21
* Added clarity for `axual_application_credential` documentation.

## [2.5.3](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.5.3) - 2025-02-21
* Added support for "compact,delete" topic retention policy
* Support for Application Credential.
* Fix for Terraform Provider crash when creating Topic Configuration took too long.

## [2.5.2](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.5.2) - 2025-01-27
* Fixes for documentation

## [2.5.1](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.5.1) - 2025-01-27
* Added multi-repo gitops guide for 3 teams: admin, topic and application teams
* Fix dependency issues in Terraform provider

## [2.5.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.5.0) - 2025-01-05
* Added schema owner to the SchemaVersion resource and datasource
* Added settings field to environment resource
* Properties in Topic and Topic Config can now be omitted
* Properties and settings in Environments can now be omitted
* Terraform import support for: `axual_environment`, `axual_topic` and `axual_schema_version`

## [2.4.2](https://github.com/Axual/terraform-provider-axual/releases/tag/2.4.2) - 2024-12-12
* Added `Instance` data source.
* Added error handling for environment, group and topic data sources.
* Added AVRO schema support to Topic data source.
* Refactored running acceptance tests to be simpler.

## [2.4.1](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.4.1) - 2024-09-23
* Documentation improvements: Concise front page and improved Connector guide.
* Fixed a bug where user can't delete group's phone number and email address.
* Fixed a bug where user can't delete all members of a group.

## [2.4.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.4.0) - 2024-09-16
* Updated shortName in Environment resource to have min length 1
* Support for Viewers (Environment, Topic, Application) and Group managers
* Support for Topic Browse Permissions: Users and Groups can be added with new resource axual_topic_browse_permissions
* Added waiting and retry when creating/updating/deleting all resources resulting in a Kafka resource.

## [2.3.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.3.0) - 2024-04-25
* Update to terraform-plugin-framework v1.7.0

## [2.2.3](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.2.3) - 2024-04-15
* Documentation updates.

## [2.2.2](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.2.2) - 2024-04-15
* Documentation updates: application, application_deployment, application_principal. Connector application guide.

## [2.2.1](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.2.1) - 2024-04-15
* Documentation update: Connector application guide.

## [2.2.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.2.0) - 2024-04-10
* Feature: Support Connector Applications
* Bugfix: When trying to approve an application access request made from the UI in terraform, it fails with an error
* Bugfix: inconsistent datatype of Members property in Links and replace deprecated endpoint
---
## [2.1.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.1.0) - 2023-10-04
* Support Managing Environments
* Support Authorizing Application Access Grants in Terraform.
* Support Managing Avro Schemas
* Rename Stream to Topic
* Support data sources for group, environment topic, application, schema version and application access grant

## [2.0.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v2.0.0) - 2023-09-21
* Feature: Add Schema Version resource support
* Feature: Add AVRO schema type support for Topic and TopicConfig
* Fix: Replace Stream expression with Topic in the docs and code source

## [1.1.3](https://github.com/Axual/terraform-provider-axual/releases/tag/v1.1.3) - 2023-08-07
* Bug: changing resource state outside Terraform does not trigger re-creating of resources
* Bug: env variables are not being used for authentication

## [1.1.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v1.1.0) - 2023-07-12
* Environment resource
* Managing access with Terraform. Doing requests to get a grant and possibility for another team to approve, reject, cancel, revoke the grant.


## [1.0.3](https://github.com/Axual/terraform-provider-axual/releases/tag/v1.0.3) - 2023-04-19
* Documentation update describing that Stream has been renamed to Topic in Self-Service UI.

## [1.0.2](https://github.com/Axual/terraform-provider-axual/releases/tag/v1.0.2) - 2022-10-13
* Documentation update. Moved guides into separate folder for guides. Fixed the version to latest in documentation examples.

## [1.0.1](https://github.com/Axual/terraform-provider-axual/releases/tag/v1.0.1) - 2022-10-11
* Documentation update on using Terraform Provider with Axual Trial

## [1.0.0](https://github.com/Axual/terraform-provider-axual/releases/tag/v1.0.0) - 2022-10-08
* Support Managing Topics
* Support Managing Topic Configuration 
* Support Managing Applications
* Support Managing Application Authentication with SSL and Oauthbearer
* Support Managing Application Authorization through Application Access Grants for auto approved environemts
* Support Managing Users
* Support Managing Groups
* Support Managing Users
