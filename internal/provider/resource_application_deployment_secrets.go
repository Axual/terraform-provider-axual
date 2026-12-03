package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// secretConfigReference is a Kafka config provider reference such as ${vault:path:key}, which Platform
// Manager refuses as a secret value. The pattern is Platform Manager's ConnectorSecretClassifier's.
var secretConfigReference = regexp.MustCompile(`\$\{[^}:]*:[^}]*}`)

// builtInConfigKeys are set by Platform Manager itself, and resolvedConfigKeys are read by it before
// it sends the config to Connect, so neither can be a secret (ConnectConstants in Platform Manager).
var (
	builtInConfigKeys  = []string{"name", "app.id", "connector.class", "environment", "connector.plugin.version"}
	resolvedConfigKeys = []string{"topics", "topics.regex", "errors.deadletterqueue.topic.name", "offsets.storage.topic",
		"consumer.override.group.id", "transforms"}
)

// secretKeyRefusal says why Platform Manager refuses key as a secret, or "" when it accepts it.
func secretKeyRefusal(key string) string {
	switch {
	case !secretConfigKeyPattern.MatchString(key):
		return "must not be empty or contain ':', '{', '}', '$' or whitespace"
	case slices.ContainsFunc(builtInConfigKeys, func(builtIn string) bool { return strings.EqualFold(builtIn, key) }):
		return "cannot be a secret: Platform Manager sets it"
	case slices.Contains(resolvedConfigKeys, key) || strings.HasPrefix(key, "topic.creation."):
		return "cannot be a secret: Platform Manager reads its value. Put it in `configs`"
	}
	return ""
}

// secretConfigsValidator checks the keys and values of `secret_configs_wo`. Its errors name the key,
// never the value, and no attribute: Terraform prints the source line of the attribute an error points
// at, and the `secret_configs_wo` line can hold the other secrets written in the configuration.
type secretConfigsValidator struct{}

func (v secretConfigsValidator) Description(_ context.Context) string {
	return "keys must not be empty, contain ':', '{', '}', '$' or whitespace, or be a key Platform Manager sets or reads; " +
		"values must not be empty, " + secretConfigMask + " or a config provider reference"
}

func (v secretConfigsValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v secretConfigsValidator) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	elements := req.ConfigValue.Elements()
	for _, key := range slices.Sorted(maps.Keys(elements)) {
		if refusal := secretKeyRefusal(key); refusal != "" {
			resp.Diagnostics.AddError("Invalid secret config key",
				fmt.Sprintf("The key %q in `secret_configs_wo` %s.", key, refusal))
		}
		value, ok := elements[key].(types.String)
		if !ok || value.IsNull() || value.IsUnknown() {
			continue
		}
		switch value.ValueString() {
		case "":
			resp.Diagnostics.AddError("Invalid secret config value",
				fmt.Sprintf("The value of %q in `secret_configs_wo` is empty.", key))
		case secretConfigMask:
			resp.Diagnostics.AddError("Invalid secret config value",
				fmt.Sprintf("The value of %q in `secret_configs_wo` is %q, the mask Platform Manager reads back for a secret. Set the secret itself.", key, secretConfigMask))
		default:
			if secretConfigReference.MatchString(value.ValueString()) {
				resp.Diagnostics.AddError("Invalid secret config value",
					fmt.Sprintf("The value of %q in `secret_configs_wo` is a config provider reference, which Platform Manager refuses as a secret. Set the secret itself, or put the reference in `configs`.", key))
			}
		}
	}
}

// configuredSecretConfigs reads the write-only `secret_configs_wo` from the configuration; the plan
// and the state never hold it. It returns nil when the map is not set.
func configuredSecretConfigs(ctx context.Context, config tfsdk.Config) (map[string]string, diag.Diagnostics) {
	var secrets types.Map
	diags := config.GetAttribute(ctx, path.Root("secret_configs_wo"), &secrets)
	if diags.HasError() || secrets.IsNull() || secrets.IsUnknown() {
		return nil, diags
	}
	values := make(map[string]string, len(secrets.Elements()))
	for key, value := range secrets.Elements() {
		text, ok := value.(types.String)
		if !ok || text.IsNull() || text.IsUnknown() {
			diags.AddError("Invalid secret config",
				fmt.Sprintf("The value of %q in `secret_configs_wo` is not a known string.", key))
			continue
		}
		values[key] = text.ValueString()
	}
	return values, diags
}

// plannedSecretConfigKeys is the planned `secret_config_keys`: the keys of the configured
// `secret_configs_wo`, unknown while the map is.
func plannedSecretConfigKeys(secrets types.Map) types.Set {
	if secrets.IsUnknown() {
		return types.SetUnknown(types.StringType)
	}
	return stringSetValue(slices.Collect(maps.Keys(secrets.Elements())))
}

// secretKeysOnly returns the keys of a configured `secret_configs_wo`, without their values.
func secretKeysOnly(secrets types.Map) map[string]string {
	keys := make(map[string]string, len(secrets.Elements()))
	for key := range secrets.Elements() {
		keys[key] = ""
	}
	return keys
}

// refuseSecretConfigs refuses secrets on a KSML or FLINK_SQL deployment. It names no attribute,
// for the reason given on secretConfigsValidator.
func refuseSecretConfigs(deploymentType string, secrets map[string]string) diag.Diagnostics {
	var diags diag.Diagnostics
	if len(secrets) > 0 && !isConnector(deploymentType) {
		diags.AddError("Secret configs are only for Connector deployments",
			fmt.Sprintf("This is a %s deployment. `secret_configs_wo` is only supported for Connector deployments; remove it.", deploymentType))
	}
	return diags
}

// warnDeletingSecrets warns when the plan leaves out secret keys the deployment stores: the apply deletes
// them from the Connector Vault, whether the key is gone or moved to `configs` as a plain value. Platform
// Manager keeps no copy, so a key dropped by mistake loses its secret.
func warnDeletingSecrets(secrets types.Map, state *ApplicationDeploymentResourceData, diags *diag.Diagnostics) {
	if secrets.IsUnknown() || diags.HasError() {
		return
	}
	var removed []string
	for key := range setMembers(state.SecretConfigKeys) {
		if _, kept := secrets.Elements()[key]; !kept {
			removed = append(removed, fmt.Sprintf("%q", key))
		}
	}
	if len(removed) == 0 {
		return
	}
	slices.Sort(removed)
	diags.AddWarning("Secrets will be deleted from the Connector Vault",
		fmt.Sprintf("This apply deletes the secrets %s from the Connector Vault: they are no longer in `secret_configs_wo`. "+
			"A key moved to `configs` is stored as a plain value instead. Platform Manager keeps no copy, so put the key back in `secret_configs_wo` if this is not intended.",
			strings.Join(removed, ", ")))
}

// missingSecretConfigs lists, quoted and sorted, the stored secrets that an update would delete only
// because the configuration does not set `secret_configs_wo`, as after an import or `terraform query`:
// a key left out of a request deletes its secret in the Vault.
func missingSecretConfigs(secrets types.Map, plan, state *ApplicationDeploymentResourceData) []string {
	if !secrets.IsNull() || plan.Configs.IsUnknown() {
		return nil
	}
	var lost []string
	for key := range setMembers(state.SecretConfigKeys) {
		if _, plain := plan.Configs.Elements()[key]; !plain {
			lost = append(lost, fmt.Sprintf("%q", key))
		}
	}
	slices.Sort(lost)
	return lost
}

func missingSecretConfigsDetail(lost []string) string {
	return fmt.Sprintf("The deployment stores the secrets %s, but secret_configs_wo is not set. This apply would delete them from the Connector Vault. "+
		"Set them in `secret_configs_wo` (with `secret_configs_wo_version` to send them again), or set `secret_configs_wo = {}` to delete them.",
		strings.Join(lost, ", "))
}

// warnMissingSecretConfigs warns in the plan and reports whether it did. Like warnClearingDeployment it
// is not an error: ModifyPlan also runs for a -replace and before a destroy, and both must work.
// refuseDeletingSecrets in Update stops the change itself.
func warnMissingSecretConfigs(secrets types.Map, plan, state *ApplicationDeploymentResourceData, diags *diag.Diagnostics) bool {
	lost := missingSecretConfigs(secrets, plan, state)
	if len(lost) == 0 {
		return false
	}
	diags.AddWarning("Missing secret_configs_wo",
		"Unless this plan replaces or destroys the deployment, the apply will fail. "+missingSecretConfigsDetail(lost))
	return true
}

// refuseDeletingSecrets stops an update that would delete stored secrets only because the configuration
// does not set `secret_configs_wo`. It runs before any request, so the deployment keeps its secrets.
func refuseDeletingSecrets(secrets types.Map, plan, state *ApplicationDeploymentResourceData, diags *diag.Diagnostics) {
	if lost := missingSecretConfigs(secrets, plan, state); len(lost) > 0 {
		diags.AddError("Missing secret_configs_wo", missingSecretConfigsDetail(lost))
	}
}

// refuseSecretsOffKafkaConnect refuses a new secret key on a deployment whose target is not a registered
// Kafka Connect cluster: Platform Manager marks new secrets only there. A stored secret stays allowed,
// as Platform Manager allows it. An unknown target is decided at apply time; a target left out of a new
// deployment is Axual Connect.
func refuseSecretsOffKafkaConnect(planned, configured types.String, secrets types.Map, stored map[string]bool, diags *diag.Diagnostics) {
	var offKafkaConnect bool
	if planned.IsUnknown() {
		offKafkaConnect = configured.IsNull()
	} else {
		offKafkaConnect = planned.IsNull() || planned.ValueString() == "" || strings.HasPrefix(planned.ValueString(), legacyAxualConnectTargetPrefix)
	}
	if !offKafkaConnect || secrets.IsNull() || secrets.IsUnknown() {
		return
	}
	var added []string
	for key := range secrets.Elements() {
		if !stored[key] {
			added = append(added, fmt.Sprintf("%q", key))
		}
	}
	if len(added) == 0 {
		return
	}
	slices.Sort(added)
	diags.AddError("Secret configs need a Kafka Connect cluster",
		fmt.Sprintf("`secret_configs_wo` sets %s, but this deployment does not target a registered Kafka Connect cluster: Platform Manager stores secrets only there. "+
			"Set `target_id` to an `axual_connect_cluster`, or put the configs in `configs`.", strings.Join(added, ", ")))
}

// secretConfigsToSend returns the secret values for an update. A secret Platform Manager already
// stores is sent as `*****`, which keeps it, unless the version changed. Any other secret is sent
// with its value: `*****` for a key with nothing stored is refused.
func secretConfigsToSend(secrets map[string]string, versionChanged bool, stored map[string]bool) map[string]string {
	toSend := make(map[string]string, len(secrets))
	for key, value := range secrets {
		if !versionChanged && stored[key] {
			value = secretConfigMask
		}
		toSend[key] = value
	}
	return toSend
}

// mergeSecretConfigs adds the secrets to the plain configs and lists their keys, sorted. The list is
// never nil: a Connector always sends secretConfigKeys, so Platform Manager never turns a plain value
// into a secret by itself.
func mergeSecretConfigs(configs map[string]string, secrets map[string]string) (map[string]string, *[]string) {
	merged := make(map[string]string, len(configs)+len(secrets))
	maps.Copy(merged, configs)
	maps.Copy(merged, secrets)
	keys := slices.Sorted(maps.Keys(secrets))
	if keys == nil {
		keys = []string{}
	}
	return merged, &keys
}

// withoutKeys returns configs without the given keys.
func withoutKeys(configs types.Map, keys map[string]string) types.Map {
	if configs.IsNull() || configs.IsUnknown() || len(keys) == 0 {
		return configs
	}
	kept := map[string]attr.Value{}
	for key, value := range configs.Elements() {
		if _, ok := keys[key]; !ok {
			kept[key] = value
		}
	}
	return types.MapValueMust(types.StringType, kept)
}

// setMembers returns the elements of a set of strings; null and unknown give none.
func setMembers(set types.Set) map[string]bool {
	values := map[string]bool{}
	if set.IsNull() || set.IsUnknown() {
		return values
	}
	for _, element := range set.Elements() {
		if text, ok := element.(types.String); ok {
			values[text.ValueString()] = true
		}
	}
	return values
}

// stringSetValue is a set of the given strings; nil gives an empty set.
func stringSetValue(values []string) types.Set {
	elements := make([]attr.Value, 0, len(values))
	for _, value := range slices.Sorted(slices.Values(values)) {
		elements = append(elements, types.StringValue(value))
	}
	return types.SetValueMust(types.StringType, elements)
}

// secretKeysForLog returns the secret keys of a request for a log line: key names only.
func secretKeysForLog(keys *[]string) []string {
	if keys == nil {
		return nil
	}
	return *keys
}
