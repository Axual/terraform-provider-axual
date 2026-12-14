package webclient

import "encoding/json"

// The `type` of a runtime on /runtimes.
const (
	RuntimeTypeConnect = "CONNECT"
	RuntimeTypeFlink   = "FLINK"
	RuntimeTypeKsml    = "KSML"
)

// AuthorizedGroup is a Group that may deploy to a runtime.
type AuthorizedGroup struct {
	Id   string `json:"id"`
	Name string `json:"name"`
}

// RuntimeResponse is a runtime of any type, from /runtimes and /runtimes/{id}. Config holds the fields of
// its type, for the caller to decode. A secret in it is always null.
type RuntimeResponse struct {
	Uid              string            `json:"id"`
	Type             string            `json:"type"`
	Name             string            `json:"name"`
	Description      string            `json:"description"`
	InstanceId       string            `json:"instanceId"`
	ClusterId        string            `json:"clusterId"`
	OwnerGroupId     string            `json:"ownerGroupId"`
	OwnerGroupName   string            `json:"ownerGroupName"`
	AuthorizedGroups []AuthorizedGroup `json:"authorizedGroups"`
	Config           json.RawMessage   `json:"config"`
}

// RuntimeSummary is one item of GET /runtimes, which has the url of a runtime instead of its config.
type RuntimeSummary struct {
	Uid              string            `json:"id"`
	Type             string            `json:"type"`
	Name             string            `json:"name"`
	Description      string            `json:"description"`
	Url              string            `json:"url"`
	InstanceId       string            `json:"instanceId"`
	ClusterId        string            `json:"clusterId"`
	OwnerGroupId     string            `json:"ownerGroupId"`
	OwnerGroupName   string            `json:"ownerGroupName"`
	AuthorizedGroups []AuthorizedGroup `json:"authorizedGroups"`
}

// RuntimeCreateRequest is the body of POST /runtimes. Config holds the fields of the type. A description
// and authorized groups without a value are left out, and Platform Manager then stores none.
type RuntimeCreateRequest struct {
	Type               string    `json:"type"`
	Name               string    `json:"name"`
	Description        *string   `json:"description,omitempty"`
	InstanceId         string    `json:"instanceId"`
	ClusterId          string    `json:"clusterId"`
	OwnerGroupId       string    `json:"ownerGroupId"`
	AuthorizedGroupIds *[]string `json:"authorizedGroupIds,omitempty"`
	Config             any       `json:"config"`
}
