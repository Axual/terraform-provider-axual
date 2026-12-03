package webclient

import "encoding/json"

// ApplicationDeploymentCreateResponse holds what the POST /application_deployments response
// exposes about the created deployment. The Uid is read from the response's Location header and is
// empty when that header is absent.
type ApplicationDeploymentCreateResponse struct {
	Uid string
}

type ApplicationDeploymentUpdateResponse interface{}

// Link is one HAL `_links` entry.
type Link struct {
	Href      string `json:"href"`
	Title     string `json:"title,omitempty"`
	Templated bool   `json:"templated,omitempty"`
}

// Links are the HAL `_links` of a response. The API advertises the actions that are valid for
// a deployment's current state as links, so the presence of a rel is the authority on whether
// that action can be taken - the same rel names are used for every application type.
type Links map[string]Link

// Link relations advertised by the Application Deployment endpoints.
const (
	RelStop    = "stop"
	RelStart   = "start"
	RelResume  = "resume"
	RelRestart = "restart"
	RelReset   = "reset"
	RelDelete  = "delete"
)

func (l Links) Has(rel string) bool {
	_, ok := l[rel]
	return ok
}

type Config struct {
	ConfigKey   string `json:"configKey"`
	ConfigValue string `json:"configValue"`
}
type ApplicationDeploymentResponse struct {
	Links   Links    `json:"_links"`
	Configs []Config `json:"configs"`
	// SecretConfigKeys lists the config keys stored as secrets, whose values read `*****`. A Platform
	// Manager older than 17.0.0 leaves it out.
	SecretConfigKeys []string `json:"secretConfigKeys,omitempty"`
	State            string   `json:"state"`
	Uid              string   `json:"uid"`
	TargetId         string   `json:"targetId,omitempty"`
	TargetVersion    string   `json:"targetVersion,omitempty"`
	Embedded         struct {
		Application struct {
			ShortName       string `json:"shortName"`
			ApplicationType string `json:"applicationType"`
			Uid             string `json:"uid"`
		} `json:"application"`
		Environment struct {
			ShortName string `json:"shortName"`
			Uid       string `json:"uid"`
		} `json:"environment"`
	} `json:"_embedded"`
}

// ApplicationDeploymentCreateRequest is the POST body. Configs is omitted when empty: a FLINK_SQL
// deployment is created with a target only and gets its SQL from a follow-up PATCH.
type ApplicationDeploymentCreateRequest struct {
	Application   string            `json:"application"`
	Environment   string            `json:"environment"`
	Configs       map[string]string `json:"configs,omitempty"`
	TargetId      string            `json:"targetId,omitempty"`
	TargetVersion string            `json:"targetVersion,omitempty"`
	// SecretConfigKeys marks the configs Platform Manager stores as secrets. Send a pointer to an empty
	// list for a Connector without secrets: left out or null, Platform Manager keeps the current marks
	// and turns a new PASSWORD field into a secret by itself. Leave it nil for KSML and FLINK_SQL,
	// which refuse it.
	SecretConfigKeys *[]string `json:"secretConfigKeys,omitempty"`
}

// ApplicationDeploymentUpdateRequest is the PATCH body. TargetId/TargetVersion are omitted when
// empty: the PATCH accepts a target change for Connector, KSML and Custom deployments, while
// FLINK_SQL rejects one outright (AXPD-11759) and is replaced instead, so its target never reaches
// this path.
type ApplicationDeploymentUpdateRequest struct {
	Configs       map[string]string `json:"configs"`
	TargetId      string            `json:"targetId,omitempty"`
	TargetVersion string            `json:"targetVersion,omitempty"`
	// SecretConfigKeys works as on ApplicationDeploymentCreateRequest.
	SecretConfigKeys *[]string `json:"secretConfigKeys,omitempty"`
	// ClearTarget sends targetId and targetVersion as null, which moves a Connector back to
	// Axual Connect. An empty TargetId alone is left out of the PATCH and keeps the old target.
	ClearTarget bool `json:"-"`
}

// changesTarget reports whether the request sets or clears the deployment target.
func (r ApplicationDeploymentUpdateRequest) changesTarget() bool {
	return r.TargetId != "" || r.TargetVersion != "" || r.ClearTarget
}

func (r ApplicationDeploymentUpdateRequest) MarshalJSON() ([]byte, error) {
	type plain ApplicationDeploymentUpdateRequest
	body, err := json.Marshal(plain(r))
	if err != nil || !r.ClearTarget {
		return body, err
	}
	fields := map[string]any{}
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	fields["targetId"] = nil
	fields["targetVersion"] = nil
	return json.Marshal(fields)
}

type ApplicationDeploymentOperationRequest struct {
	Action string `json:"action"`
}

type ApplicationDeploymentFindByApplicationAndEnvironmentResponse struct {
	Embedded struct {
		ApplicationDeploymentResponses []ApplicationDeploymentResponse `json:"application_deployments"`
	} `json:"_embedded"`
}

type ApplicationDeploymentStatusResponse struct {
	ConnectorState struct {
		State string `json:"state"`
		Trace string `json:"trace,omitempty"`
	} `json:"connectorState"`
	// TaskStates is only reported for Connector deployments. Connect keeps a connector `Running`
	// while one of its tasks has failed, so the tasks decide whether it really runs.
	TaskStates []struct {
		Id     int    `json:"id"`
		Status string `json:"status"`
		Trace  string `json:"trace,omitempty"`
	} `json:"taskStates"`
	KsmlStatus struct {
		Status string `json:"status"`
	} `json:"ksmlStatus"`
	FlinkStatus struct {
		Status string `json:"status"`
	} `json:"flinkStatus"`
	Links Links `json:"_links"`
}
