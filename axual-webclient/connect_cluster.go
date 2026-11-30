package webclient

import (
	"encoding/json"
	"fmt"
	"strings"
)

// GetConnectCluster reads one registered Kafka Connect cluster by id.
func (c *Client) GetConnectCluster(instanceId string, clusterId string, id string) (*ConnectClusterResponse, error) {
	o := ConnectClusterResponse{}
	err := c.RequestAndMap("GET", fmt.Sprintf("%s/instances/%s/clusters/%s/kafka-connects/%s", c.ApiURL, instanceId, clusterId, id), nil, nil, &o)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// FindConnectClusterByName looks up a registered Kafka Connect cluster by its name, since the API
// has no server-side name filter for this resource (unlike e.g. groups). Pages through the list
// until a match is found or every page has been read.
func (c *Client) FindConnectClusterByName(instanceId string, clusterId string, name string) (*ConnectClusterInlineResponse, error) {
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
	return c.RequestAndMap("DELETE", fmt.Sprintf("%s/instances/%s/clusters/%s/kafka-connects/%s", c.ApiURL, instanceId, clusterId, id), nil, nil, nil)
}
