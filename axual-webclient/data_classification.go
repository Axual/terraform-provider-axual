package webclient

import (
	"fmt"
	"net/url"
	"strings"
)

// The Platform Manager paths of the two kinds of data classification levels.
const (
	ConfidentialitiesPath = "confidentialities"
	IntegritiesPath       = "integrities"
)

// DataClassificationLevel is one confidentiality or integrity level of the tenant.
type DataClassificationLevel struct {
	Uid         string
	Level       string
	Description string
	Color       string
}

// FindDataClassificationLevel returns the level with this name from path (ConfidentialitiesPath or
// IntegritiesPath), or nil when there is none. Platform Manager has no search for levels, so it reads the whole
// list. It stores a level in lowercase, so the name is matched without regard to case.
func (c *Client) FindDataClassificationLevel(path string, name string) (*DataClassificationLevel, error) {
	items, err := c.ListAll(path, nil)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	for _, item := range items {
		if strings.EqualFold(item.String("level"), name) {
			return &DataClassificationLevel{
				Uid:         item.String("uid"),
				Level:       item.String("level"),
				Description: item.String("description"),
				Color:       item.String("color"),
			}, nil
		}
	}
	return nil, nil
}

// CheckDataClassificationLevel reads the level with this ID from path (ConfidentialitiesPath or IntegritiesPath).
// The error is NotFoundError when the tenant has no such level.
func (c *Client) CheckDataClassificationLevel(path string, uid string) error {
	return c.RequestAndMap("GET", fmt.Sprintf("%s/%s/%s", c.ApiURL, path, url.PathEscape(uid)), nil, nil, nil)
}
