package webclient

type TopicResponse struct {
	Properties      map[string]interface{} `json:"properties"`
	Name            string                 `json:"name"`
	Description     interface{}            `json:"description"`
	KeyType         string                 `json:"keyType"`
	ValueType       string                 `json:"valueType"`
	RetentionPolicy string                 `json:"retentionPolicy"`
	Tags            []string               `json:"tags"`
	Uid             string                 `json:"uid"`
	Embedded        struct {
		KeySchema struct {
			Name string `json:"name"`
			Uid  string `json:"uid"`
		} `json:"keySchema"`
		ValueSchema struct {
			Name string `json:"name"`
			Uid  string `json:"uid"`
		} `json:"valueSchema"`
		Owners struct {
			Name string `json:"name"`
			Uid  string `json:"uid"`
		} `json:"owners"`
		Viewers []struct {
			Name string `json:"name"`
			Uid  string `json:"uid"`
		} `json:"viewers,omitempty"`
		// The levels are nil when the topic has none. The answer to a PATCH never has them.
		Confidentiality *TopicLevel `json:"confidentiality,omitempty"`
		Integrity       *TopicLevel `json:"integrity,omitempty"`
	} `json:"_embedded"`
}

// TopicLevel is the confidentiality or integrity level of a topic.
type TopicLevel struct {
	Uid   string `json:"uid"`
	Level string `json:"level"`
}

type TopicRequest struct {
	Name            string                 `json:"name,omitempty"`
	Description     string                 `json:"description"`
	KeyType         string                 `json:"keyType,omitempty"`
	KeySchema       string                 `json:"keySchema"`
	ValueType       string                 `json:"valueType,omitempty"`
	ValueSchema     string                 `json:"valueSchema"`
	Owners          string                 `json:"owners,omitempty"`
	Viewers         []string               `json:"viewers"`
	RetentionPolicy string                 `json:"retentionPolicy,omitempty"`
	Properties      map[string]interface{} `json:"properties,omitempty"`
	// Tags is left out when nil, which keeps the tags the topic has; an empty list removes them.
	Tags *[]string `json:"tags,omitempty"`
	// The URLs of the levels. Left out when empty, which keeps the levels the topic has.
	Confidentiality string `json:"confidentiality,omitempty"`
	Integrity       string `json:"integrity,omitempty"`
}

type TopicsByNameResponse struct {
	Embedded struct {
		Topics []struct {
			Name string `json:"name"`
			Uid  string `json:"uid"`
		} `json:"streams"`
	} `json:"_embedded"`
}
