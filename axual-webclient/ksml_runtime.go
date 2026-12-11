package webclient

// CreateKsmlRuntime registers a KSML runtime. Config of req is a KsmlRuntimeConfig.
func (c *Client) CreateKsmlRuntime(req RuntimeCreateRequest) (*KsmlRuntimeResponse, error) {
	req.Type = RuntimeTypeKsml
	return ksmlRuntime(c.CreateRuntime(req))
}

// GetKsmlRuntime reads a runtime by its id. Type of the answer says whether it is a KSML runtime.
func (c *Client) GetKsmlRuntime(id string) (*KsmlRuntimeResponse, error) {
	return ksmlRuntime(c.GetRuntime(id))
}

func (c *Client) UpdateKsmlRuntime(id string, req KsmlRuntimeUpdateRequest) (*KsmlRuntimeResponse, error) {
	return ksmlRuntime(c.UpdateRuntime(id, req))
}

func (c *Client) DeleteKsmlRuntime(id string) error {
	return c.DeleteRuntime(id)
}

func ksmlRuntime(runtime *RuntimeResponse, err error) (*KsmlRuntimeResponse, error) {
	if err != nil {
		return nil, err
	}
	o := KsmlRuntimeResponse{
		Uid:              runtime.Uid,
		Type:             runtime.Type,
		Name:             runtime.Name,
		Description:      runtime.Description,
		InstanceId:       runtime.InstanceId,
		ClusterId:        runtime.ClusterId,
		OwnerGroupId:     runtime.OwnerGroupId,
		AuthorizedGroups: runtime.AuthorizedGroups,
	}
	// A runtime of another type has other config fields; the caller checks Type.
	if runtime.Type != RuntimeTypeKsml {
		return &o, nil
	}
	if err := runtime.decodeConfig(&o.Config); err != nil {
		return nil, err
	}
	return &o, nil
}
