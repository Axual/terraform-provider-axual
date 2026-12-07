package tests

import (
	webclient "axual-webclient"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// MaskTopicConfigValueFields replaces the masked value fields of a topic config outside Terraform, as the
// Self-Service UI does. The masked key fields are kept. Each field is "name" or "name:strict".
func MaskTopicConfigValueFields(resourceName string, fields ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, id, err := clientAndID(s, resourceName, "id")
		if err != nil {
			return err
		}
		current, err := client.GetTopicConfigFields(id)
		if err != nil {
			return err
		}
		request := webclient.TopicConfigMaskedFieldsRequest{ValueFields: parseMaskedFields(fields)}
		for _, f := range current.KeyFields {
			if f.IsMasked && f.IsMaskedEditable {
				request.KeyFields = append(request.KeyFields, webclient.MaskedField{Name: f.Name, IsStrict: f.IsStrict})
			}
		}
		return client.SetTopicConfigMaskedFields(id, request)
	}
}

// MaskSchemaFields replaces the masked fields of a schema outside Terraform. Each field is "name" or "name:strict".
func MaskSchemaFields(schemaID string, fields ...string) error {
	client, err := apiClient()
	if err != nil {
		return err
	}
	return client.SetSchemaMaskedFields(schemaID, parseMaskedFields(fields))
}

// CheckTopicConfigMaskedFields checks the fields that the topic config itself masks in Platform Manager. Each
// field is "name" or "name:strict"; fields masked only by the schema are left out.
func CheckTopicConfigMaskedFields(resourceName string, key, value []string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, id, err := clientAndID(s, resourceName, "id")
		if err != nil {
			return err
		}
		fields, err := client.GetTopicConfigFields(id)
		if err != nil {
			return err
		}
		pick := func(fields []webclient.TopicConfigField) []string {
			var out []string
			for _, f := range fields {
				if f.IsMasked && f.IsMaskedEditable {
					out = append(out, maskedFieldString(f.Name, f.IsStrict))
				}
			}
			return out
		}
		if err := sameFields("key", pick(fields.KeyFields), key); err != nil {
			return err
		}
		return sameFields("value", pick(fields.ValueFields), value)
	}
}

// CheckSchemaMaskedFields checks the masked fields of the schema whose ID is in attribute of resourceName.
func CheckSchemaMaskedFields(resourceName, attribute string, want ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client, id, err := clientAndID(s, resourceName, attribute)
		if err != nil {
			return err
		}
		fields, err := client.GetSchemaFields(id)
		if err != nil {
			return err
		}
		var got []string
		for _, f := range fields {
			if f.IsMasked {
				got = append(got, maskedFieldString(f.Name, f.IsStrict))
			}
		}
		return sameFields("schema", got, want)
	}
}

func clientAndID(s *terraform.State, resourceName, attribute string) (*webclient.Client, string, error) {
	rs, ok := s.RootModule().Resources[resourceName]
	if !ok {
		return nil, "", fmt.Errorf("%s is not in the state", resourceName)
	}
	client, err := apiClient()
	if err != nil {
		return nil, "", err
	}
	return client, rs.Primary.Attributes[attribute], nil
}

func parseMaskedFields(fields []string) []webclient.MaskedField {
	var out []webclient.MaskedField
	for _, f := range fields {
		name, strict := strings.CutSuffix(f, ":strict")
		out = append(out, webclient.MaskedField{Name: name, IsStrict: strict})
	}
	return out
}

func maskedFieldString(name string, strict bool) string {
	if strict {
		return name + ":strict"
	}
	return name
}

func sameFields(side string, got, want []string) error {
	slices.Sort(got)
	want = slices.Clone(want)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		return fmt.Errorf("masked %s fields in Platform Manager are %v, expected %v", side, got, want)
	}
	return nil
}
