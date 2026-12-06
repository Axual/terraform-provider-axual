package webclient

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// MaskedField is a field to mask, as Platform Manager takes it in a PUT. A strict field stays masked when a
// user asks to see the data unmasked and the environment enforces data masking.
type MaskedField struct {
	Name     string `json:"name"`
	IsStrict bool   `json:"isStrict"`
}

// SchemaField is one field of a schema in the answer of GET /schemas/{id}/fields: every field of every
// version of the schema, and every stored masked field.
type SchemaField struct {
	Name     string `json:"name"`
	IsStrict bool   `json:"isStrict"`
	IsMasked bool   `json:"isMasked"`
}

// TopicConfigField is one field in the answer of GET /stream_configs/{id}/fields. A field masked on the
// schema has IsMaskedEditable = false.
type TopicConfigField struct {
	Name             string `json:"name"`
	IsStrict         bool   `json:"isStrict"`
	IsMasked         bool   `json:"isMasked"`
	IsStrictEditable bool   `json:"isStrictEditable"`
	IsMaskedEditable bool   `json:"isMaskedEditable"`
}

// TopicConfigFields is the answer of GET /stream_configs/{id}/fields. A side without a schema version is
// empty, also when masked fields are stored for it.
type TopicConfigFields struct {
	KeyFields   []TopicConfigField `json:"keyFields"`
	ValueFields []TopicConfigField `json:"valueFields"`
}

// TopicConfigMaskedFieldsRequest is the body of PUT /stream_configs/{id}/fields. It replaces all masked
// fields of the topic config. Platform Manager needs both lists, so nil is sent as [].
type TopicConfigMaskedFieldsRequest struct {
	KeyFields   []MaskedField `json:"keyFields"`
	ValueFields []MaskedField `json:"valueFields"`
}

type schemaFieldsResponse struct {
	Fields []SchemaField `json:"fields"`
}

type schemaMaskedFieldsRequest struct {
	MaskedFields []MaskedField `json:"maskedFields"`
}

// GetSchemaFields reads the fields of a schema with their masked status. 15.0.x, 16.0.x and later have it.
func (c *Client) GetSchemaFields(schemaID string) ([]SchemaField, error) {
	var o schemaFieldsResponse
	err := c.RequestAndMap("GET", fmt.Sprintf("%s/schemas/%s/fields", c.ApiURL, url.PathEscape(schemaID)), nil, nil, &o)
	if err != nil {
		return nil, err
	}
	return o.Fields, nil
}

// SetSchemaMaskedFields replaces the masked fields of a schema. An empty list masks no field.
func (c *Client) SetSchemaMaskedFields(schemaID string, fields []MaskedField) error {
	if fields == nil {
		fields = []MaskedField{}
	}
	return c.putJSON(fmt.Sprintf("%s/schemas/%s/fields", c.ApiURL, url.PathEscape(schemaID)), schemaMaskedFieldsRequest{MaskedFields: fields})
}

// GetTopicConfigFields reads the fields of the key and value schema of a topic config with their masked
// status. It uses /stream_configs: 15.0.x does not have /topic_configs/{id}/fields.
func (c *Client) GetTopicConfigFields(topicConfigID string) (*TopicConfigFields, error) {
	var o TopicConfigFields
	err := c.RequestAndMap("GET", fmt.Sprintf("%s/stream_configs/%s/fields", c.ApiURL, url.PathEscape(topicConfigID)), nil, nil, &o)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// SetTopicConfigMaskedFields replaces the masked fields of a topic config.
func (c *Client) SetTopicConfigMaskedFields(topicConfigID string, request TopicConfigMaskedFieldsRequest) error {
	if request.KeyFields == nil {
		request.KeyFields = []MaskedField{}
	}
	if request.ValueFields == nil {
		request.ValueFields = []MaskedField{}
	}
	return c.putJSON(fmt.Sprintf("%s/stream_configs/%s/fields", c.ApiURL, url.PathEscape(topicConfigID)), request)
}

func (c *Client) putJSON(endpoint string, body any) error {
	marshal, err := json.Marshal(body)
	if err != nil {
		return err
	}
	headers := map[string]string{"Content-Type": "application/json"}
	return c.RequestAndMap("PUT", endpoint, strings.NewReader(string(marshal)), headers, nil)
}
