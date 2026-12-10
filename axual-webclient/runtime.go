package webclient

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
)

// CreateRuntime registers a runtime of any type on a Cluster of an Instance.
func (c *Client) CreateRuntime(req RuntimeCreateRequest) (*RuntimeResponse, error) {
	return c.sendRuntime("POST", fmt.Sprintf("%s/runtimes", c.ApiURL), req)
}

func (c *Client) GetRuntime(id string) (*RuntimeResponse, error) {
	o := RuntimeResponse{}
	if err := c.RequestAndMap("GET", c.runtimeURL(id), nil, nil, &o); err != nil {
		return nil, err
	}
	return &o, nil
}

// UpdateRuntime sends a PATCH with body, which changes only the fields in it, and of `config` only the
// fields that has.
func (c *Client) UpdateRuntime(id string, body any) (*RuntimeResponse, error) {
	return c.sendRuntime("PATCH", c.runtimeURL(id), body)
}

func (c *Client) DeleteRuntime(id string) error {
	return c.RequestAndMap("DELETE", c.runtimeURL(id), nil, nil, nil)
}

// ListRuntimes returns the runtimes of the tenant that match every filter. A filter without a value is
// left out. Each one compares the whole value, the name ignoring case.
func (c *Client) ListRuntimes(runtimeType, instanceId, clusterId, name string) ([]RuntimeSummary, error) {
	// The runtimes list cannot be sorted by id, the default of ListAll. Platform Manager orders equal
	// names by id.
	params := url.Values{"sort": {"name,asc"}}
	for key, value := range map[string]string{"type": runtimeType, "instanceId": instanceId, "clusterId": clusterId, "name": name} {
		if value != "" {
			params.Set(key, value)
		}
	}
	items, err := c.ListAll("runtimes", params)
	if err != nil {
		return nil, err
	}
	marshal, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	runtimes := make([]RuntimeSummary, 0, len(items))
	if err := json.Unmarshal(marshal, &runtimes); err != nil {
		return nil, err
	}
	return runtimes, nil
}

func (c *Client) runtimeURL(id string) string {
	return fmt.Sprintf("%s/runtimes/%s", c.ApiURL, url.PathEscape(id))
}

func (c *Client) sendRuntime(method, target string, body any) (*RuntimeResponse, error) {
	marshal, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	o := RuntimeResponse{}
	if err := c.RequestAndMap(method, target, bytes.NewReader(marshal), nil, &o); err != nil {
		return nil, err
	}
	return &o, nil
}
