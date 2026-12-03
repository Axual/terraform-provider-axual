# `configs` of `axual_application_deployment` stays sensitive until Platform Manager 17 is the LTS release

`secret_configs_wo` (AXPD-12673) keeps connector secrets out of the plan and the state. It needs
Platform Manager 17.0.0 and a Kafka Connect cluster. Users on Platform Manager 15.x or 16.x, and all
Axual Connect users, still keep passwords in `configs`, and every provider release supports
Platform Manager 15.x, 16.x and 17.x. So `configs` stays sensitive: nothing breaks on upgrade, and
Platform Manager 17 users get `secret_configs_wo`. `configs` becomes plain in a major release once
Platform Manager 17 is the LTS release.

## Considered options

| | Option | Why not |
|---|---|---|
| a | Make `configs` sensitive only below Platform Manager 17 | Terraform reads the schema before the provider knows the Platform Manager version, and a provider cannot mark a value as sensitive at runtime |
| b | Bring the Platform Manager feature to 16.x and 15.x | 15.x has no Kafka Connect clusters, 16.x needs a large backport, and neither helps Axual Connect users |
| c | Release a major version with plain `configs` and keep a 3.x line for Platform Manager 15 and 16 | Every later change needs two pull requests, two test runs and two releases until 15 and 16 are out of support |
| d | Make `configs` plain now | Passwords of Platform Manager 15, 16 and Axual Connect users show in plans and CI logs, and they have nothing to move them to |
| e | A switch (environment variable or provider setting) that picks the schema | The plan differs per machine for the same state, and the docs can describe only one schema |
| **f** | **Keep `configs` sensitive, make it plain once Platform Manager 17 is the LTS release** | **Chosen** |

## Consequences

- Plans on Platform Manager 17 still hide plain connector configs, and `terraform query` writes
  `configs = null # sensitive`, as in 3.3.0, so exported connectors need their configs written by hand.
- When `configs` becomes plain, the upgrade note tells users to move secrets to `secret_configs_wo`,
  or to wrap them in `sensitive()` or pass them through a variable with `sensitive = true`: a wrapped
  value stays hidden inside a plain `configs`, also in `terraform show` and on drift.
- Change `TestSensitiveFields_onlyRealSecretsAreSensitive` and `TestSecretConfigsValidators` only
  together with this decision.
