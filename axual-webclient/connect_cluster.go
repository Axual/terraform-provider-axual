package webclient

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Platform Manager 17.0.0 serves Kafka Connect clusters on /runtimes. An older one has only the endpoints
// of an Instance-Cluster, which 17.0.0 deprecates. The id of a Kafka Connect cluster is the same on both.

// connectRuntimeFields are the fields of a Kafka Connect cluster that /runtimes has next to `config`.
// Every other field of a patch belongs in `config`.
var connectRuntimeFields = map[string]bool{"description": true, "ownerGroupId": true, "authorizedGroupIds": true}

// GetConnectCluster reads one registered Kafka Connect cluster by id.
func (c *Client) GetConnectCluster(instanceId string, clusterId string, id string) (*ConnectClusterResponse, error) {
	runtimes, err := c.UsesRuntimes()
	if err != nil {
		return nil, err
	}
	if runtimes {
		return connectCluster(instanceId, clusterId)(c.GetRuntime(id))
	}
	o := ConnectClusterResponse{}
	err = c.RequestAndMap("GET", fmt.Sprintf("%s/instances/%s/clusters/%s/kafka-connects/%s", c.ApiURL, instanceId, clusterId, id), nil, nil, &o)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// FindConnectClusterByName looks up a registered Kafka Connect cluster by its exact name. /runtimes
// filters on the name, ignoring case. The endpoints of an Instance-Cluster have no name filter, so there
// it pages through the list until a match is found or every page has been read.
func (c *Client) FindConnectClusterByName(instanceId string, clusterId string, name string) (*ConnectClusterInlineResponse, error) {
	runtimes, err := c.UsesRuntimes()
	if err != nil {
		return nil, err
	}
	if runtimes {
		found, err := c.ListRuntimes(RuntimeTypeConnect, instanceId, clusterId, name)
		if err != nil {
			return nil, err
		}
		for _, runtime := range found {
			if runtime.Name == name {
				return &ConnectClusterInlineResponse{
					Id:               runtime.Uid,
					Name:             runtime.Name,
					Description:      runtime.Description,
					OwnerGroupId:     runtime.OwnerGroupId,
					OwnerGroupName:   runtime.OwnerGroupName,
					ConnectUrl:       runtime.Url,
					AuthorizedGroups: connectAuthorizedGroups(runtime.AuthorizedGroups),
				}, nil
			}
		}
		return nil, NotFoundError
	}
	page := 0
	for {
		o := ConnectClusterListResponse{}
		url := fmt.Sprintf("%s/instances/%s/clusters/%s/kafka-connects?page=%d&size=50", c.ApiURL, instanceId, clusterId, page)
		if err := c.RequestAndMap("GET", url, nil, nil, &o); err != nil {
			return nil, err
		}
		for _, cluster := range o.Embedded.KafkaConnects {
			if cluster.Name == name {
				return &cluster, nil
			}
		}
		page++
		if page >= o.Page.TotalPages {
			return nil, NotFoundError
		}
	}
}

// CreateConnectCluster registers a Kafka Connect cluster on an Instance-Cluster. Platform Manager checks
// the Connect URL, the Vault login and the log viewer before it saves. The answer has no log viewer and
// no owner name, so read the cluster with GetConnectCluster afterwards.
func (c *Client) CreateConnectCluster(instanceId string, clusterId string, req ConnectClusterCreateRequest) (*ConnectClusterCreateResponse, error) {
	runtimes, err := c.UsesRuntimes()
	if err != nil {
		return nil, err
	}
	if runtimes {
		request := RuntimeCreateRequest{
			Type:         RuntimeTypeConnect,
			Name:         req.Name,
			InstanceId:   instanceId,
			ClusterId:    clusterId,
			OwnerGroupId: req.OwnerGroupId,
			Config: connectRuntimeConfig{
				ConnectUrl:                req.ConnectUrl,
				ConnectApiAuthentication:  req.ConnectApiAuthentication,
				ConnectApiUsername:        req.ConnectApiUsername,
				ConnectApiPassword:        req.ConnectApiPassword,
				ConnectApiTruststore:      req.ConnectApiTruststore,
				AuthMethod:                req.AuthMethod,
				ConnectorVaultUrl:         req.ConnectorVaultUrl,
				ConnectorVaultPath:        req.ConnectorVaultPath,
				ConnectorVaultApprolePath: req.ConnectorVaultApprolePath,
				ConnectorVaultNamespace:   req.ConnectorVaultNamespace,
				RoleId:                    req.RoleId,
				SecretId:                  req.SecretId,
				LogViewerUrl:              req.LogViewerUrl,
			},
		}
		if req.Description != "" {
			request.Description = &req.Description
		}
		if len(req.AuthorizedGroupIds) > 0 {
			request.AuthorizedGroupIds = &req.AuthorizedGroupIds
		}
		runtime, err := c.CreateRuntime(request)
		if err != nil {
			return nil, err
		}
		return &ConnectClusterCreateResponse{Id: runtime.Uid}, nil
	}
	marshal, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	o := ConnectClusterCreateResponse{}
	err = c.RequestAndMap("POST", fmt.Sprintf("%s/instances/%s/clusters/%s/kafka-connects", c.ApiURL, instanceId, clusterId), strings.NewReader(string(marshal)), nil, &o)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// UpdateConnectCluster sends a PATCH with only the keys in patch. A key with a nil value clears the
// field; a key that is not there leaves the field as it is.
func (c *Client) UpdateConnectCluster(instanceId string, clusterId string, id string, patch map[string]any) (*ConnectClusterResponse, error) {
	runtimes, err := c.UsesRuntimes()
	if err != nil {
		return nil, err
	}
	if runtimes {
		body, config := map[string]any{}, map[string]any{}
		for key, value := range patch {
			if connectRuntimeFields[key] {
				body[key] = value
			} else {
				config[key] = value
			}
		}
		if len(config) > 0 {
			body["config"] = config
		}
		return connectCluster(instanceId, clusterId)(c.UpdateRuntime(id, body))
	}
	marshal, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	o := ConnectClusterResponse{}
	err = c.RequestAndMap("PATCH", fmt.Sprintf("%s/instances/%s/clusters/%s/kafka-connects/%s", c.ApiURL, instanceId, clusterId, id), strings.NewReader(string(marshal)), nil, &o)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// DeleteConnectCluster removes the registration and its secrets in Vault. Platform Manager refuses it
// while a connector deployment still targets the cluster.
func (c *Client) DeleteConnectCluster(instanceId string, clusterId string, id string) error {
	runtimes, err := c.UsesRuntimes()
	if err != nil {
		return err
	}
	if runtimes {
		return c.DeleteRuntime(id)
	}
	return c.RequestAndMap("DELETE", fmt.Sprintf("%s/instances/%s/clusters/%s/kafka-connects/%s", c.ApiURL, instanceId, clusterId, id), nil, nil, nil)
}

// connectCluster maps the answer of /runtimes to the answer of the Kafka Connect endpoints. The runtime
// must be a Kafka Connect cluster on the given Instance-Cluster: /runtimes/{id} finds a runtime by its id
// alone, where the Kafka Connect endpoints answer 404.
func connectCluster(instanceId, clusterId string) func(*RuntimeResponse, error) (*ConnectClusterResponse, error) {
	return func(runtime *RuntimeResponse, err error) (*ConnectClusterResponse, error) {
		if err != nil {
			return nil, err
		}
		if !runtime.is(RuntimeTypeConnect, instanceId, clusterId) {
			return nil, NotFoundError
		}
		config := connectRuntimeConfig{}
		if err := runtime.decodeConfig(&config); err != nil {
			return nil, err
		}
		return &ConnectClusterResponse{
			Id:                       runtime.Uid,
			Name:                     runtime.Name,
			Description:              runtime.Description,
			OwnerGroupId:             runtime.OwnerGroupId,
			OwnerGroupName:           runtime.OwnerGroupName,
			ConnectUrl:               config.ConnectUrl,
			ConnectApiAuthentication: config.ConnectApiAuthentication,
			ConnectApiUsername:       config.ConnectApiUsername,
			AuthMethod:               config.AuthMethod,
			LogViewerUrl:             config.LogViewerUrl,
			AuthorizedGroups:         connectAuthorizedGroups(runtime.AuthorizedGroups),
			ConnectApiTruststore:     config.ConnectApiTruststore,
			VaultConfig: ConnectClusterVaultConfig{
				ConnectorVaultUrl:         config.ConnectorVaultUrl,
				ConnectorVaultPath:        config.ConnectorVaultPath,
				ConnectorVaultApprolePath: config.ConnectorVaultApprolePath,
				ConnectorVaultNamespace:   config.ConnectorVaultNamespace,
			},
		}, nil
	}
}

func connectAuthorizedGroups(groups []AuthorizedGroup) []ConnectClusterAuthorizedGroup {
	if groups == nil {
		return nil
	}
	out := make([]ConnectClusterAuthorizedGroup, 0, len(groups))
	for _, group := range groups {
		out = append(out, ConnectClusterAuthorizedGroup(group))
	}
	return out
}
