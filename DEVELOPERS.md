# Developer Guide

This guide is for developers who want to contribute to the Terraform Provider for Axual Platform or build it locally for development purposes.

## Prerequisites

- [Terraform](https://www.terraform.io/downloads.html) 1.14 or newer, to run every acceptance test. Users of the provider need less, see Requirements in [README.md](README.md)
  - Recommended: `brew install hashicorp/tap/terraform`. Homebrew itself no longer ships Terraform, so an old `terraform` from Homebrew does not update. To replace it, run `brew uninstall terraform`, `brew tap hashicorp/tap` and `brew install hashicorp/tap/terraform`
- [Go](https://golang.org/dl/): the version on the `go` line of `go.mod`. Go 1.21 or newer downloads it by itself, unless `GOTOOLCHAIN=local` is set
  - Recommended: `brew install go`
- Access to an Axual Platform instance for testing (local deployment or Axual Cloud)

## Development Setup

### 1. Configure Local Provider Override

Create or edit the file `~/.terraformrc` to use your locally built provider instead of the one from the registry:

```hcl
provider_installation {
  dev_overrides {
    "axual.com/hackz/axual" = "/Users/<your-username>/go/bin"
  }

  # For all other providers, install them directly from their origin provider
  # registries as normal. If you omit this, Terraform will _only_ use
  # the dev_overrides block, and so no other providers will be available.
  direct {}
}
```

Replace `<your-username>` with your actual username.

### 2. Install Dependencies

Navigate to the `terraform-provider-axual` directory and download dependencies:

```bash
go mod tidy
```

### 3. Build and Install the Provider

Build and install the provider to your local `$GOPATH/bin`:

```bash
go install
```

Alternatively:

```bash
go build -o $GOPATH/bin/
```

### 4. Test Your Local Provider

Navigate to `terraform-provider-axual/examples/axual` and configure the `provider.tf` file with your credentials. With the dev override configured in `~/.terraformrc`, you can now run:

```bash
terraform plan
terraform apply
```

**Note:** You don't need to run `terraform init` when using dev overrides.

### Troubleshooting Development Setup

If you encounter issues with Go not being found or the provider not being recognized, ensure your environment variables are set correctly in `~/.zshrc` (or `~/.bashrc`):

```bash
export GOPATH=$HOME/go
export GOROOT="$(brew --prefix golang)/libexec"
export PATH="$PATH:${GOPATH}/bin:${GOROOT}/bin"
```

## Debugging

### Debugging in IntelliJ IDEA using Delve

There are four IntelliJ IDEA run configurations available in the `.run` folder.

#### Steps:

1. Install Delve:
   ```bash
   brew install delve
   ```

2. Run **"Axual build to _bin"** to generate the executable in `/go/bin` named `terraform-provider-axual`

3. Run **"Axual Delve binary"** (Run icon) to start Delve's debugging session on this binary

4. Run **"Axual Go Remote"** (Debug icon) to connect IntelliJ to the Delve debugging session. You'll see output like:
   ```
   TF_REATTACH_PROVIDERS='{"axual...
   ```

5. Copy the entire `TF_REATTACH_PROVIDERS` string and export it as an environment variable:
   ```bash
   export TF_REATTACH_PROVIDERS='{"axual...'
   ```
   **Note:** On macOS, this only works in a separate terminal session. Run terraform commands from the same iTerm terminal session.

6. Set a breakpoint in your code and run a terraform command (e.g., `terraform plan` or `terraform apply`). Execution will stop at your breakpoint.

7. When done debugging:
   ```bash
   unset TF_REATTACH_PROVIDERS
   ```

**Alternative:** To debug without generating the binary first, run **"Axual Delve project"** (Run icon).

### Debugging the Webclient Module

The `axual-webclient-exec` module is available for testing and debugging the `axual-webclient` module independently of Terraform functionality.

## Logging

### Logging in axual-webclient

Use Go's standard `log` package:

```go
log.Println("strings.NewReader(string(marshal))", strings.NewReader(string(marshal)))
```

### Logging in the internal folder

Use Terraform's logging framework:

```go
tflog.Error(ctx, "MARSHAL", map[string]interface{}{
  "MARSHAL": string(marshal),
})
```

Then run Terraform with the appropriate log level:

```bash
TF_LOG=ERROR terraform apply -auto-approve
```

Available log levels: `TRACE`, `DEBUG`, `INFO`, `WARN`, `ERROR`

**Note:** Logging only works when using a locally compiled provider, not when using a provider from the registry.

## Documentation

### Generating Documentation

To generate Terraform provider documentation from schema definitions and templates:

```bash
go generate
```

This command generates documentation based on:
- Templates in the `templates/` directory
- `MarkdownDescription` fields in resource schemas

## Terraform Manifest File

The `terraform-registry-manifest.json` file contains:
- **version**: Numeric version of the manifest format (not the provider version)
- **protocol_versions**: Set to `6.0` because this provider uses the Terraform Plugin Framework

## Acceptance Tests

### Prerequisites

Before running acceptance tests:

1. **Configure Tenant:**
   - Update your Tenant's `SupportedAuthenticationMethods` to enable:
     - SSL
     - SCRAM_SHA_512
     - OAUTHBEARER
   - Set the `Update and Deploy Owned Resources` settings to **All Group Members**
   - Set the `Enable Schema Roles for your users` settings to **Disabled**

2. **Configure Test Config:**

   In [`internal/tests/test_config.yaml`](./internal/tests/test_config.yaml), update:
   - `apiUrl`: Base URL of the Axual API (e.g. `https://platform.local/api`). Used by both the
     provider block and the direct API check helpers in `test_provider.go` — single source of truth.
   - `authUrl`: OAuth2 token endpoint (e.g.
     `https://platform.local/auth/realms/axual/protocol/openid-connect/token`). Also shared by the
     provider block and the API check helpers.
   - `realm`: Authentication realm (e.g. `axual`). Shared by the provider block and the API check
     helpers. Optional — defaults to `axual` when omitted.
   - `instanceName` and `instanceShortName` to point to an instance with:
     - `EnabledAuthenticationMethod` are SSL, SCRAM_SHA_512, OAUTHBEARER
       - SSL using `Axual Dummy Root CA` as the Signing Authority
     - `GranularBrowsePermission` is enabled
     - `ConnectSupport` is enabled
     - KSML is enabled for the tenant. Before Platform Manager 17.0.0 the instance has a `KSML Provisioner` configured; from 17.0.0 a KSML provisioner is reachable from Platform Manager (see `ksmlRuntimeUrl` below)
     - has an `Apicurio` Schema Registry configured
     - `certificateReusePreventionLevel` is set to `None`
   - `groupName`: A group you are a member of
   - `userEmail`: Your email
   - `username`: Your username
   - `password`: Your password
   - `iamGroupTests`: Optional. `true` runs the IAM group tests, see "Verify Test User Permissions" below. Default `false`.
   - `tenantSettingsTests`: Optional. `true` runs the tests that change the tenant settings, see "Verify Test User Permissions" below. Default `false`.

   The following values are only needed by the Flink cluster tests
   (`internal/tests/FlinkClusterResource`) and the Flink parts of the Application Deployment tests.
   They are **not** shipped with the repository: you must supply them yourself from a Ververica
   Platform namespace you have access to. The committed `YOUR_...` placeholders are not working
   values, and the Flink suites skip themselves while any of the three is still a placeholder.
   - `ververicaUrl`: Base URL of **your own** Ververica Platform API — there is no fixed URL to copy
     here, use the one of the Ververica Platform your instance talks to. Exposed to the test
     fixtures as `local.ververica_url` and used as the `url` of `axual_flink_cluster`.
   - `ververicaApiToken`: A Ververica Platform API token scoped to that namespace, with permission
     to manage deployments. Exposed as `local.ververica_api_token` and used as the `api_token` of
     `axual_flink_cluster`. Treat it as a secret — never commit a real token.
   - `clusterId`: The Uid of the Instance-Cluster in your Axual instance that the Flink cluster is
     registered against. Exposed as `local.cluster_id` and used as the `cluster_id` of
     `axual_flink_cluster`.
   - `ververicaWorkspace`, `ververicaNamespace`, `ververicaDeploymentTarget`: the Ververica
     workspace, namespace and deployment target the Flink Cluster is registered in. Optional; they
     default to `defaultworkspace`, `default` and `default-target`. The API validates all three
     against Ververica on create, so set them if your namespace differs — the fixtures read them as
     `local.ververica_workspace`, `local.ververica_namespace` and `local.ververica_deployment_target`.

   Both `internal/tests/FlinkClusterResource` and the Flink parts of the Application Deployment
   tests register their own Flink Clusters (`tf-test-flink-cluster` and
   `tf-test-flink-deployment-cluster`) on the Instance-Cluster named by `clusterId`. Platform Manager
   17.0.0 and later allows several Flink Clusters per Instance-Cluster, so one that is already there
   does not get in the way. A Flink Cluster name must be unique in the tenant, though: delete a
   `tf-test-flink-*` cluster left behind by a test run that failed part-way through, or the next run
   fails during its setup step. Platform Manager 16.0.x allows only one Flink Cluster per
   Instance-Cluster and refuses a second one with `"Only one Flink Cluster per Instance Cluster is
   allowed"`: there, delete any Flink Cluster on that Instance-Cluster first.

   `ksmlRuntimeUrl` and `ksmlRuntimeUrl2` are only for the KSML runtime tests (`internal/tests/KsmlRuntimeResource` and
   `TestApplicationDeploymentKSMLRuntimeResource`). They register their own KSML runtimes on `clusterId`,
   need a Platform Admin, and skip on a Platform Manager older than 17.0.0. `TestApplicationDeploymentKSMLResource`
   skips on 17.0.0 or later.
   - `ksmlRuntimeUrl`: a KSML provisioner that Platform Manager can reach. The deployment test starts a KSML
     application on it. Several KSML runtimes may share one URL.
   - `ksmlRuntimeUrl2`: optional, a second KSML provisioner. The deployment test moves its deployment to a KSML
     runtime with this URL; without it, that runtime uses `ksmlRuntimeUrl`.

   The following values are only needed by the Kafka Connect tests
   (`internal/tests/ConnectClusterDataSource` and `internal/tests/ApplicationDeploymentStateResource`).
   These tests never register a Kafka Connect cluster themselves, so they need two that a Tenant
   Admin already registered on one Instance-Cluster: one with `auth_method` `MTLS` and one with
   `SASL_SCRAM`. The suites skip themselves while any of these is still a `YOUR_...` placeholder.
   - `connectClusterInstanceId`: the Uid of the Instance the two Kafka Connect clusters belong to.
   - `connectClusterClusterId`: the Uid of the Cluster they are registered on.
   - `connectClusterMtlsId`, `connectClusterMtlsName`: the id and name of the `MTLS` Kafka Connect
     cluster.
   - `connectClusterSaslId`, `connectClusterSaslName`: the id and name of the `SASL_SCRAM` Kafka
     Connect cluster.

   - `connectPluginVersion`: optional, the version of the `http-sink` plugin
     (`io.axual.connect.plugins.http.HttpSinkConnector`) that the Connector deployments name as
     `target_version`. Default `1.0.0`. Both Connect clusters need the plugin in this version.
   - `connectHttpSinkEndpoint`: optional, the `endpoint` of those deployments, `local.http_sink_endpoint`
     in the fixtures. The plugin refuses a configuration when the Connect workers cannot reach the
     endpoint, so every Connector test fails with "Could not connect to the endpoint". Default
     `http://http-sink-target.kafka.svc.cluster.local:8080/`, a service of a local platform. On a cloud
     platform without it, use a URL that the workers of every Connect cluster the tests use can reach,
     such as the Connect URL of the instance. `http://localhost:8083/` is not enough: it works on
     registered Connect clusters, but the Axual Connect workers refuse it. The test topics stay empty,
     so nothing is sent to it.

   The fixtures read them as `local.connect_cluster_instance_id`, `local.connect_cluster_cluster_id`,
   `local.connect_cluster_mtls_id`, `local.connect_cluster_mtls_name`, `local.connect_cluster_sasl_id`,
   `local.connect_cluster_sasl_name` and `local.connect_plugin_version`. The tests deploy Connector
   applications owned by `groupName` on both Connect clusters, so `groupName` must be one of the
   authorized Groups of both, or Platform Manager refuses the deployments with 403. Add it to the
   authorized Groups of both clusters before you run the tests.

   The following values are only needed by `internal/tests/ConnectClusterResource`, which registers its
   own Kafka Connect clusters (`tf-test-kc-*`) on `connectClusterInstanceId` and
   `connectClusterClusterId` with `axual_connect_cluster`. Platform Manager checks the Connect URL and
   the Vault login before it saves, so the values must work from Platform Manager. The URL can be the
   one of a Kafka Connect cluster that is registered already. The suite skips itself while any of
   these is still a `YOUR_...` placeholder.
   - `connectClusterRegisterUrl`: the Kafka Connect REST URL.
   - `connectClusterVaultUrl`, `connectClusterVaultPath`: the Vault and the secrets engine path where
     the connector secrets go.
   - `connectClusterVaultRoleId`, `connectClusterVaultSecretId`: an AppRole that can log in to that
     Vault. Treat the secret id as a secret.
   - `connectClusterVaultApprolePath`: optional, the AppRole auth path. Default `approle`.
   - `connectClusterApiUsername`, `connectClusterApiPassword`: the `BASIC_AUTH` login of the Kafka
     Connect REST API at `connectClusterRegisterUrl`. Leave both out for a REST API without a login:
     the clusters are then registered with `NO_AUTH`, and the test also switches to `BASIC_AUTH` and
     back. With a login, every cluster is registered with it, and the switch is skipped, because a
     REST API with a login turns `NO_AUTH` away. Set both or neither. Treat the password as a
     secret. Platform Manager logs in to the REST API with a user name and password only, not with a
     client certificate.

   `TestConnectClusterWithConnector` runs a KC+TLS connector on the cluster it registers, so the
   workers at `connectClusterRegisterUrl` must log in to Kafka with mTLS, and `connectClusterVaultPath`
   must be where they read the connector secrets. `TestConnectClusterWithSaslConnector`
   (`internal/tests/ConnectClusterResource`) does the same for `SASL_SCRAM`: it registers
   `tf-test-kc-run-sasl` and runs a KC+SASL connector on it. It needs its own values, for Connect
   workers that log in to Kafka with SASL_SCRAM. While any required one is still a
   `YOUR_...` placeholder, it skips, or fails with `strict: true`:
   - `connectClusterSaslRegisterUrl`: the Kafka Connect REST URL of those workers.
   - `connectClusterSaslVaultUrl`, `connectClusterSaslVaultPath`: the Vault and the secrets engine path
     those workers read the connector secrets from.
   - `connectClusterSaslVaultRoleId`, `connectClusterSaslVaultSecretId`: an AppRole that can log in to
     that Vault. Treat the secret id as a secret.
   - `connectClusterSaslVaultApprolePath`: optional, the AppRole auth path. Default `approle`.
   - `connectClusterSaslApiUsername`, `connectClusterSaslApiPassword`: optional, the `BASIC_AUTH` login
     of that REST API, as above. Set both or neither.

   The following values are only needed by the Cluster, Instance and Instance-Cluster tests
   (`internal/tests/ClusterResource`, `internal/tests/ClusterDataSource`,
   `internal/tests/InstanceResource`, `internal/tests/InstanceClusterResource` and
   `TestListClustersAndInstances`). These tests register their own Clusters and Instances with
   Terraform, all on one Kafka cluster you already have. Platform Manager only checks that it can
   connect, so several test Clusters can point at the same Kafka cluster. The suites skip themselves
   while any of these is still a `YOUR_...` placeholder; the Instance-Cluster test also needs the three
   `schemaRegistry...` values.
   - `kafkaBootstrapServers`: the bootstrap servers of an MTLS listener of the Kafka cluster.
   - `kafkaClientCertificateFile`, `kafkaClientPrivateKeyFile`: paths to PEM files of a client
     certificate and its private key. Platform Manager creates topics and ACLs with it, so it must be
     a superuser on the Kafka cluster.
   - `kafkaTruststoreFile`: path to a PEM file with the CA chain of the broker certificates.
   - `instanceCaCertificateFile`: path to a PEM file with the CA that signs application certificates.
     It becomes the `ca_certificates` of the test Instances.
   - `schemaRegistryUrl`, `schemaRegistryUsername`, `schemaRegistryPassword`: an Apicurio registry
     and a `Basic-Auth` login for it. The URL is the one Platform Manager uses: it ends with
     `/apis/registry/v3` for Platform Manager 16.1.0 and later, and with `/apis/registry/v2` for
     older versions. The test also creates an AVRO topic, so the registry must accept schemas. Treat
     the password as a secret - never commit a real one.

   The fixtures read them as `local.kafka_bootstrap_servers`, `local.kafka_client_certificate_file`,
   `local.kafka_client_private_key_file`, `local.kafka_truststore_file`,
   `local.instance_ca_certificate_file`, `local.schema_registry_url`, `local.schema_registry_username`
   and `local.schema_registry_password`. The tests need the Tenant Admin role. On Platform Manager
   before 16.0.0, the Instance test skips its `flink_enabled = true` step, and before 16.1.0 the
   Instance-Cluster test skips its `api` and `client_endpoints` steps.

3. **Verify Test User Permissions:**

   Ensure your test user has these roles:
   - Tenant Admin (needed for creating Groups)
   - Platform Admin (needed for the KSML runtime tests)
   - Application Author
   - Environment Author
   - Topic Author
   - Schema Author
   - Schema Admin (needed for deleting Schemas not assigned to your Group)

   The IAM group tests (`TestGroupResourceIamManaged` and `TestGroupDataSourceIamManaged`) run only when
   `test_config.yaml` has `iamGroupTests: true`. The default is `false`, and a missing key also means `false`.
   Write the value without quotes. Turn it on when you work on IAM-managed groups, and run the acceptance tests once
   with it on before a release: CI runs no acceptance tests. The tests need the Tenant Admin role. They change a
   tenant setting: when IAM group management is off, they switch it on (with automatic group creation off) for the
   run and switch it off again at the end. A run that is stopped with Ctrl-C or `-timeout` leaves it on and leaves
   the test group behind, so switch it off in the tenant settings and delete the group. With `iamGroupTests: true`
   the tests fail, and do not skip, when the test user is not a Tenant Admin or the tenant has Axual group
   management off.

   The tests that change the tenant settings (`TestTenantSettingsResource`, `TestTenantSettingsBeforeInstance` and
   `TestTenantSettingsBeforeApplication`) run only when `test_config.yaml` has `tenantSettingsTests: true`. The default
   is `false`, and a missing key also means `false`. They need the Tenant Admin role. They change login methods, group
   management, Flink and other settings of your tenant, and put them back at the end. A run that is stopped with
   Ctrl-C or `-timeout` cannot put them back, so use a test tenant and check its settings after a stopped run.
   `TestTenantSettingsQuery` changes nothing and always runs.

   A test skips when a value it needs is empty or still a `YOUR_` placeholder, and a package whose tests all skip
   still reports `ok`. Set `strict: true` for a release run: such a test then fails with the name of the missing
   value. Tests for a feature of a newer Platform Manager still skip (for example registered Kafka Connect
   clusters and service accounts before 16.0.0, and KSML runtimes before 17.0.0). On a stack without Ververica,
   also set `flinkTests: false`: the Flink tests then skip on purpose.

4. **Creating Test Users:**
   Some tests (e.g., `TopicBrowsePermissionsResource`) require existing users to be referenced. Update the test files in [`internal/tests/TopicBrowsePermissionsResource/`](./internal/tests/TopicBrowsePermissionsResource/) with email addresses of users that exist in your test environment.
   
   Create the following test user in the authentication provider and log in into the self-service.
   - ***User1***
     - `FirstName`: Ben
     - `LastNAame`: Foo
     - `Email`: ben.foo@example.com
     - `Roles`: `APPLICATION_AUTHOR`, `ENVIRONMENT_AUTHOR`, `STREAM_AUTHOR`

5. **Configure Provider Connection:**

   Edit [`internal/tests/test_provider.go`](./internal/tests/test_provider.go) to connect to your target environment.

### Running Tests with IntelliJ IDEA

#### Run All Tests

Execute the [`.run/Run all the tests.run.xml`](.run/Run%20all%20the%20tests.run.xml) configuration.

**Environment Variables:**
- `TF_ACC=1` - Built-in safety variable to prevent accidentally running tests on a live environment
- `TF_ACC_TERRAFORM_PATH` - Path to Terraform binary (e.g., `/opt/homebrew/bin/terraform`)
  - Use Terraform 1.14 or newer. With an older binary these tests are skipped:
    - below 1.14 (`terraform query`): `TestListResources`, `TestListClustersAndInstances`, `TestConnectClusterQuery` and `TestTenantSettingsQuery`
    - below 1.11 (write-only attributes): `TestApplicationDeploymentSecretConfigs`
  - These tests have no version check, so they fail. All but `TestUserResource` leave resources behind on the instance.
    - below 1.8 (`moved` block to another resource type): `TestApplicationAccessGrantDecisionFromApproval`
    - below 1.7 (`removed` blocks): `TestUserResource`, `TestImportThenApply`, `TestApplicationDeploymentStateImportNotFound` and `TestExportedAxualConnectDeploymentStaysStopped`
- `TF_LOG=INFO` - Optional but highly recommended for debugging

**Go Tool Arguments:**
- `-p 1` - Disable parallelization to prevent conflicts when creating shared resources
- `-count 1` - Disable test caching to allow running the same tests multiple times

#### Run a Single Test

1. Click the test icon in the IntelliJ IDEA gutter (left of the test function)
2. Choose `Modify Run Configurations`
3. Add environment variables:
   ```
   TF_ACC=1;TF_ACC_TERRAFORM_PATH=/opt/homebrew/bin/terraform;TF_LOG=INFO
   ```
4. Apply → Run test

#### Recommended Testing Order

When running tests for the first time, try them in this order to verify your setup:
1. `topic_data_source_test.go`
2. `application_deployment_resource_test.go`
3. All tests together

**Note:** If a test fails, you may need to manually delete resources using the Axual Platform UI.

### Running Tests with VS Code or Command Line

#### Option 1: Using Environment File

1. Create a `local.env` file in your project root:
   ```bash
   AXUAL_PASSWORD=<INSERT_PASSWORD>
   AXUAL_USERNAME=<INSERT_USERNAME>
   TF_ACC=1
   TF_ACC_TERRAFORM_PATH=/opt/homebrew/bin/terraform
   TF_LOG=INFO
   ```

2. Run tests:
   ```bash
   go test -p 1 -count 1 -timeout 3h ./internal/tests/...
   ```

   That runs the acceptance tests, which need a reachable instance. The unit tests live in two other
   places and need nothing: `internal/provider` (provider helpers) and the separate `axual-webclient`
   module.
   ```bash
   go test -count 1 ./internal/provider/
   (cd axual-webclient && go test -count 1 ./...)
   ```

   Note that everything under `./internal/tests/...` is an acceptance test: the test provider reads
   its credentials from `test_config.yaml`, so nothing skips for a missing `TF_ACC`. The Flink, Kafka
   Connect, Cluster, Instance and KSML runtime suites are the exception: they skip while their
   `YOUR_...` placeholders are still in place.
   Narrow a run with `-run '<TestName>'` while working on one suite — a full run creates and destroys
   every fixture, and an interrupted one leaves resources behind that have to be cleaned by hand.

#### Option 2: Inline Environment Variables

Run tests with environment variables set inline:

```bash
AXUAL_PASSWORD='your_password' \
AXUAL_USERNAME='your_username' \
TF_ACC=1 \
TF_ACC_TERRAFORM_PATH='/opt/homebrew/bin/terraform' \
TF_LOG='INFO' \
go test -p 1 -count 1 -timeout 3h ./internal/tests/...
```

### Connecting to Different Environments

To run tests against a different Axual Platform instance (e.g., Axual Cloud), set `apiUrl`,
`authUrl` and `realm` in [`internal/tests/test_config.yaml`](./internal/tests/test_config.yaml).
These keys drive both the Terraform provider block and the direct API check helpers — no need to
edit `test_provider.go`. `realm` is optional and defaults to `axual`.

**Example for Axual Cloud:**

```yaml
apiUrl: "https://axual.cloud/api"
authUrl: "https://axual.cloud/auth/realms/<your-realm-name>/protocol/openid-connect/token"
realm: "<your-realm-name>"
```

## Writing Tests

### Test Coverage Requirements

When writing acceptance tests, ensure you test:

1. **Creating the resource**
2. **Updating every field:**
   - Optional fields should be able to be removed
   - Sets and Maps:
     - Can be empty
     - Can contain more than one element
3. **Importing** the resource
4. **Deletion** (automatic by the acceptance test framework)

### Certificate Files in Tests

All test certificate and private key files live in a single shared folder: [`internal/tests/sharedCerts/`](./internal/tests/sharedCerts/). Tests resolve paths through helpers so the same files can be referenced from any test package.

**Adding a new cert:** drop the `.cer` / `.crt` / `.key` / `.pem` file into `internal/tests/sharedCerts/`.

**Referencing certs in Terraform config (`.tf`) files:**

Use the `{{CERTS}}` placeholder. `GetFile()` substitutes it with the absolute path to the shared folder at runtime.

```hcl
resource "axual_application_principal" "example" {
  principal   = file("{{CERTS}}/generic_application_1.cer")
  private_key = file("{{CERTS}}/generic_application_1.key")
}
```

**Referencing certs in Go test code:**

Use the `CertPath()` helper from the `internal/tests` package. It returns the absolute path to a named cert.

```go
import . "axual.com/terraform-provider-axual/internal/tests"

CheckBodyMatchesFile(
    "axual_application_principal.example",
    "principal",
    CertPath("generic_application_1.cer"),
)
```

`CertsDir()` is also available if you need the directory itself.

### Preventing Automatic Resource Deletion

To prevent a test from destroying a resource (useful for debugging):

```terraform
resource "axual_group" "team-integrations" {
  name          = "testgroup9999"
  phone_number  = "+6112356789"
  email_address = "test.user@axual.com"
  members       = [
    "18ac7e79ce4d4063b53787d969742ddd",
  ]
  lifecycle {
    prevent_destroy = true
  }
}
```

**Note:** The test will fail, but this is useful for inspecting what the test actually created in the Axual Platform API.

### Test Logging

Enable logging during test execution:

1. Edit the Go Test run configuration
2. Add environment variable: `TF_LOG=INFO`
3. Add logging statements in your code:
   ```go
   tflog.Info(ctx, fmt.Sprintf("delete group successful for group: %q", data.Id.ValueString()))
   ```

**Note:** Logging only works with a locally compiled provider, not when using a provider from the registry.

### Test Debugging

To debug acceptance tests in IntelliJ IDEA:

1. Set a breakpoint in the resource file (e.g., `resource_group.go`)
2. Add username and password environment variables to the run configuration or temporarily hardcode them
3. Click the Debug button

**Note:** Debugging only works with a locally compiled provider, not when using a provider from the registry.

## Release Process

See [RELEASE_PROCEDURE.md](./RELEASE_PROCEDURE.md): the version, the release changes, the tests on three Platform
Manager versions, the tag and the release notes.
