package webclient

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Platform Manager 17.0.0 serves Flink Clusters on /runtimes. An older one has only the endpoints of an
// Instance-Cluster, which 17.0.0 deprecates. The id of a Flink Cluster is the same on both.

func (c *Client) CreateFlinkCluster(instanceId string, clusterId string, req FlinkClusterRequest) (*FlinkClusterResponse, error) {
	runtimes, err := c.usesRuntimes()
	if err != nil {
		return nil, err
	}
	if runtimes {
		return flinkCluster(instanceId, clusterId)(c.CreateRuntime(RuntimeCreateRequest{
			Type:               RuntimeTypeFlink,
			Name:               req.Name,
			Description:        req.Description,
			InstanceId:         instanceId,
			ClusterId:          clusterId,
			OwnerGroupId:       req.OwnerGroupId,
			AuthorizedGroupIds: req.AuthorizedGroupIds,
			Config:             flinkRuntimeConfigFrom(req),
		}))
	}
	o := FlinkClusterResponse{}
	marshal, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	err = c.RequestAndMap("POST", fmt.Sprintf("%s/instances/%s/clusters/%s/flink-clusters", c.ApiURL, instanceId, clusterId), strings.NewReader(string(marshal)), nil, &o)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (c *Client) GetFlinkCluster(instanceId string, clusterId string, id string) (*FlinkClusterResponse, error) {
	runtimes, err := c.usesRuntimes()
	if err != nil {
		return nil, err
	}
	if runtimes {
		return flinkCluster(instanceId, clusterId)(c.GetRuntime(id))
	}
	o := FlinkClusterResponse{}
	err = c.RequestAndMap("GET", fmt.Sprintf("%s/instances/%s/clusters/%s/flink-clusters/%s", c.ApiURL, instanceId, clusterId, id), nil, nil, &o)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (c *Client) UpdateFlinkCluster(instanceId string, clusterId string, id string, req FlinkClusterRequest) (*FlinkClusterResponse, error) {
	runtimes, err := c.usesRuntimes()
	if err != nil {
		return nil, err
	}
	if runtimes {
		return flinkCluster(instanceId, clusterId)(c.UpdateRuntime(id, flinkRuntimeUpdateRequest{
			Description:        req.Description,
			OwnerGroupId:       req.OwnerGroupId,
			AuthorizedGroupIds: req.AuthorizedGroupIds,
			Config:             flinkRuntimeConfigFrom(req),
		}))
	}
	o := FlinkClusterResponse{}
	marshal, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	err = c.RequestAndMap("PATCH", fmt.Sprintf("%s/instances/%s/clusters/%s/flink-clusters/%s", c.ApiURL, instanceId, clusterId, id), strings.NewReader(string(marshal)), nil, &o)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (c *Client) DeleteFlinkCluster(instanceId string, clusterId string, id string) error {
	runtimes, err := c.usesRuntimes()
	if err != nil {
		return err
	}
	if runtimes {
		return c.DeleteRuntime(id)
	}
	err = c.RequestAndMap("DELETE", fmt.Sprintf("%s/instances/%s/clusters/%s/flink-clusters/%s", c.ApiURL, instanceId, clusterId, id), nil, nil, nil)
	if err != nil {
		return err
	}
	return nil
}

func flinkRuntimeConfigFrom(req FlinkClusterRequest) flinkRuntimeConfig {
	registries := []SchemaRegistryConfig{}
	if req.SchemaRegistries != nil {
		registries = *req.SchemaRegistries
	}
	return flinkRuntimeConfig{
		Url:              req.Url,
		Workspace:        req.Workspace,
		Namespace:        req.Namespace,
		DeploymentTarget: req.DeploymentTarget,
		ApiToken:         req.ApiToken,
		SchemaRegistries: registries,
	}
}

// flinkCluster maps the answer of /runtimes to the answer of the Flink Cluster endpoints. The runtime
// must be a Flink Cluster on the given Instance-Cluster: /runtimes/{id} finds a runtime by its id alone,
// where the Flink Cluster endpoints answer that there is none.
func flinkCluster(instanceId, clusterId string) func(*RuntimeResponse, error) (*FlinkClusterResponse, error) {
	return func(runtime *RuntimeResponse, err error) (*FlinkClusterResponse, error) {
		if err != nil {
			return nil, err
		}
		if !runtime.is(RuntimeTypeFlink, instanceId, clusterId) {
			return nil, NotFoundError
		}
		config := flinkRuntimeConfig{}
		if err := runtime.decodeConfig(&config); err != nil {
			return nil, err
		}
		return &FlinkClusterResponse{
			SchemaRegistries: config.SchemaRegistries,
			Name:             runtime.Name,
			Description:      runtime.Description,
			Url:              config.Url,
			Workspace:        config.Workspace,
			Namespace:        config.Namespace,
			DeploymentTarget: config.DeploymentTarget,
			Uid:              runtime.Uid,
			OwnerGroupId:     runtime.OwnerGroupId,
			OwnerGroupName:   runtime.OwnerGroupName,
			AuthorizedGroups: runtime.AuthorizedGroups,
		}, nil
	}
}
