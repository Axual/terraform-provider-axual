package tests

import (
	webclient "axual-webclient"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The levels that DataClassificationLevels makes, by kind. Platform Manager stores level names in lowercase.
var testLevels = map[string][]string{
	webclient.ConfidentialitiesPath: {"tf-test-conf-a", "tf-test-conf-b"},
	webclient.IntegritiesPath:       {"tf-test-int-a", "tf-test-int-b"},
}

// DataClassificationLevels switches data classification on in the tenant of the login and makes the levels
// tf-test-conf-a, tf-test-conf-b, tf-test-int-a and tf-test-int-b, with the description "Terraform test level" and
// the color #336699. It returns their ids by name. When the test ends, it puts the switch back and deletes the
// levels, so it runs only with tenantSettingsTests: true. Run it before resource.Test: the cleanup must run after
// the topics that use the levels are destroyed.
func DataClassificationLevels(t *testing.T) map[string]string {
	t.Helper()
	tenant := SaveTenantSettings(t)
	client, err := apiClient()
	if err != nil {
		t.Fatalf("unable to build API client: %v", err)
	}
	ids := map[string]string{}
	for path, names := range testLevels {
		for _, name := range names {
			// A stopped earlier run can leave a level behind: use it.
			level, err := client.FindDataClassificationLevel(path, name)
			if err != nil {
				t.Fatalf("unable to read the %s: %v", path, err)
			}
			if level == nil {
				body, _ := json.Marshal(map[string]string{"level": name, "description": "Terraform test level", "color": "#336699"})
				var created struct {
					Uid string `json:"uid"`
				}
				if err := client.RequestAndMap("POST", fmt.Sprintf("%s/%s", client.ApiURL, path), strings.NewReader(string(body)), nil, &created); err != nil {
					t.Fatalf("unable to create level %s: %v", name, err)
				}
				level = &webclient.DataClassificationLevel{Uid: created.Uid}
			}
			ids[name] = level.Uid
			path, uid := path, level.Uid
			t.Cleanup(func() {
				if err := client.RequestAndMap("DELETE", fmt.Sprintf("%s/%s/%s", client.ApiURL, path, uid), nil, nil, nil); err != nil {
					t.Errorf("unable to delete level %s: %v", name, err)
				}
			})
		}
	}
	// Registered after the levels, so it runs before their deletion.
	t.Cleanup(func() {
		if err := SetDataClassification(client, tenant.Uid, tenant.DataClassificationEnabled); err != nil {
			t.Errorf("unable to put data classification back to %v: %v", tenant.DataClassificationEnabled, err)
		}
	})
	if err := SetDataClassification(client, tenant.Uid, true); err != nil {
		t.Fatalf("unable to switch data classification on: %v", err)
	}
	return ids
}

// SetDataClassification switches data classification of the tenant on or off.
func SetDataClassification(client *webclient.Client, tenantUid string, enabled bool) error {
	body := fmt.Sprintf(`{"dataClassificationEnabled":%v}`, enabled)
	return client.RequestAndMap("PATCH", fmt.Sprintf("%s/tenants/%s", client.ApiURL, tenantUid), strings.NewReader(body), nil, nil)
}

// SetDataClassificationOff switches data classification of the tenant of the login off, for a test step.
func SetDataClassificationOff(t *testing.T) {
	t.Helper()
	client, err := apiClient()
	if err != nil {
		t.Fatalf("unable to build API client: %v", err)
	}
	tenant, err := client.GetTenant()
	if err != nil {
		t.Fatalf("unable to read the tenant: %v", err)
	}
	if err := SetDataClassification(client, tenant.Uid, false); err != nil {
		t.Fatalf("unable to switch data classification off: %v", err)
	}
}

// SetTopicConfidentiality changes the confidentiality level of a topic outside Terraform, as the Self-Service UI does.
func SetTopicConfidentiality(t *testing.T, topicName string, levelUid string) {
	t.Helper()
	client, err := apiClient()
	if err != nil {
		t.Fatalf("unable to build API client: %v", err)
	}
	topic := topicByName(t, client, topicName)
	body, _ := json.Marshal(map[string]string{"confidentiality": fmt.Sprintf("%s/%s/%s", client.ApiURL, webclient.ConfidentialitiesPath, levelUid)})
	if err := client.RequestAndMap("PATCH", fmt.Sprintf("%s/streams/%s", client.ApiURL, topic.Uid), strings.NewReader(string(body)), nil, nil); err != nil {
		t.Fatalf("unable to change the confidentiality level of topic %s: %v", topicName, err)
	}
}

// CheckTopicLevels checks the confidentiality and integrity level names of a topic in Platform Manager itself.
func CheckTopicLevels(topicName, confidentiality, integrity string) func(*terraform.State) error {
	return func(*terraform.State) error {
		client, err := apiClient()
		if err != nil {
			return err
		}
		found, err := client.GetTopicByName(topicName)
		if err != nil {
			return err
		}
		if len(found.Embedded.Topics) != 1 {
			return fmt.Errorf("found %d topics named %s", len(found.Embedded.Topics), topicName)
		}
		topic, err := client.GetTopic(found.Embedded.Topics[0].Uid)
		if err != nil {
			return err
		}
		level := func(l *webclient.TopicLevel) string {
			if l == nil {
				return ""
			}
			return l.Level
		}
		if level(topic.Embedded.Confidentiality) != confidentiality || level(topic.Embedded.Integrity) != integrity {
			return fmt.Errorf("topic %s has levels %q and %q in Platform Manager, expected %q and %q", topicName,
				level(topic.Embedded.Confidentiality), level(topic.Embedded.Integrity), confidentiality, integrity)
		}
		return nil
	}
}

func topicByName(t *testing.T, client *webclient.Client, name string) *webclient.TopicResponse {
	t.Helper()
	found, err := client.GetTopicByName(name)
	if err != nil || len(found.Embedded.Topics) != 1 {
		t.Fatalf("unable to find topic %s: %v", name, err)
	}
	topic, err := client.GetTopic(found.Embedded.Topics[0].Uid)
	if err != nil {
		t.Fatalf("unable to read topic %s: %v", name, err)
	}
	return topic
}
