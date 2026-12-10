package webclient

// SchemaRegistryConfig is one schema registry endpoint a Flink Cluster or a KSML runtime reads
// schemas from. Flink SQL jobs over AVRO topics need it: the platform injects the url into the
// generated table DDL.
type SchemaRegistryConfig struct {
	Type string `json:"type"`
	Url  string `json:"url"`
}

type FlinkClusterResponse struct {
	SchemaRegistries []SchemaRegistryConfig `json:"schemaRegistries"`
	Name             string                 `json:"name"`
	Description      string                 `json:"description"`
	Url              string                 `json:"url"`
	Workspace        string                 `json:"workspace"`
	Namespace        string                 `json:"namespace"`
	DeploymentTarget string                 `json:"deploymentTarget"`
	Uid              string                 `json:"id"`
	OwnerGroupId     string                 `json:"ownerGroupId"`
	OwnerGroupName   string                 `json:"ownerGroupName"`
	AuthorizedGroups []AuthorizedGroup      `json:"authorizedGroups"`
}

// FlinkClusterRequest is the body of both the create POST and the update PATCH. Description and
// SchemaRegistries are pointers and always serialised: the PATCH only applies fields present in the
// body, so clearing either one needs an explicit null - an omitted key leaves the old value alone.
type FlinkClusterRequest struct {
	Name             string  `json:"name,omitempty"`
	Description      *string `json:"description"`
	Url              string  `json:"url,omitempty"`
	Workspace        string  `json:"workspace,omitempty"`
	Namespace        string  `json:"namespace,omitempty"`
	DeploymentTarget string  `json:"deploymentTarget,omitempty"`
	ApiToken         string  `json:"apiToken,omitempty"`

	SchemaRegistries *[]SchemaRegistryConfig `json:"schemaRegistries"`

	OwnerGroupId string `json:"ownerGroupId,omitempty"`
	// Omitted keeps the stored groups, an empty array clears them. The API rejects an explicit null.
	AuthorizedGroupIds *[]string `json:"authorizedGroupIds,omitempty"`
}

// flinkRuntimeConfig is the `config` object of a runtime of type FLINK.
type flinkRuntimeConfig struct {
	Url              string `json:"url,omitempty"`
	Workspace        string `json:"workspace,omitempty"`
	Namespace        string `json:"namespace,omitempty"`
	DeploymentTarget string `json:"deploymentTarget,omitempty"`
	// Left out keeps the stored token. A token that is sent always counts as a change.
	ApiToken string `json:"apiToken,omitempty"`
	// Send a list, never nil: /runtimes keeps the stored list for a null, and [] empties it.
	SchemaRegistries []SchemaRegistryConfig `json:"schemaRegistries"`
}

// flinkRuntimeUpdateRequest is the body of PATCH /runtimes/{id} for a Flink Cluster. Description is always
// serialised: clearing it needs an explicit null. The name of a runtime is fixed and not sent.
type flinkRuntimeUpdateRequest struct {
	Description        *string            `json:"description"`
	OwnerGroupId       string             `json:"ownerGroupId,omitempty"`
	AuthorizedGroupIds *[]string          `json:"authorizedGroupIds,omitempty"`
	Config             flinkRuntimeConfig `json:"config"`
}
