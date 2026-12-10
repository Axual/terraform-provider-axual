package webclient

import (
	"errors"
	"net/http"
	"reflect"
	"testing"
)

const connectRuntimeAnswer = `{"id":"cc1","type":"CONNECT","name":"connect","description":"d","instanceId":"i1","clusterId":"c1",` +
	`"ownerGroupId":"g1","ownerGroupName":"A","authorizedGroups":[{"id":"g2","name":"B"}],` +
	`"config":{"connectUrl":"https://connect.example.com","connectApiAuthentication":"BASIC_AUTH","connectApiUsername":"user",` +
	`"connectApiPassword":null,"connectApiTruststore":"pem","authMethod":"MTLS","connectorVaultUrl":"https://vault.example.com",` +
	`"connectorVaultPath":"connectors","connectorVaultApprolePath":"approle","connectorVaultNamespace":"ns","roleId":null,` +
	`"secretId":null,"logViewerUrl":"https://logs.example.com"}}`

const connectClusterAnswer = `{"id":"cc1","name":"connect","description":"d","ownerGroupId":"g1","ownerGroupName":"A",` +
	`"connectUrl":"https://connect.example.com","connectApiAuthentication":"BASIC_AUTH","connectApiUsername":"user",` +
	`"authMethod":"MTLS","logViewerUrl":"https://logs.example.com","authorizedGroups":[{"id":"g2","name":"B"}],` +
	`"connectApiTruststore":"pem","vaultConfig":{"connectorVaultUrl":"https://vault.example.com","connectorVaultPath":"connectors",` +
	`"connectorVaultApprolePath":"approle","connectorVaultNamespace":"ns"}}`

var wantConnectCluster = &ConnectClusterResponse{
	Id: "cc1", Name: "connect", Description: "d", OwnerGroupId: "g1", OwnerGroupName: "A",
	ConnectUrl: "https://connect.example.com", ConnectApiAuthentication: "BASIC_AUTH", ConnectApiUsername: "user",
	AuthMethod: "MTLS", LogViewerUrl: "https://logs.example.com",
	AuthorizedGroups:     []ConnectClusterAuthorizedGroup{{Id: "g2", Name: "B"}},
	ConnectApiTruststore: "pem",
	VaultConfig: ConnectClusterVaultConfig{ConnectorVaultUrl: "https://vault.example.com", ConnectorVaultPath: "connectors",
		ConnectorVaultApprolePath: "approle", ConnectorVaultNamespace: "ns"},
}

func connectCreateRequest() ConnectClusterCreateRequest {
	return ConnectClusterCreateRequest{Name: "connect", ConnectUrl: "https://connect.example.com", ConnectApiAuthentication: "NO_AUTH",
		AuthMethod: "MTLS", OwnerGroupId: "g1", ConnectorVaultUrl: "https://vault.example.com", ConnectorVaultPath: "connectors",
		RoleId: "role", SecretId: "secret"}
}

// Platform Manager 17.0.0 serves Kafka Connect clusters on /runtimes, an older one only on the endpoints
// of an Instance-Cluster. Both answers map to the same ConnectClusterResponse.
func TestConnectClusterCallsFollowThePlatformManagerVersion(t *testing.T) {
	const perType = "/instances/i1/clusters/c1/kafka-connects"
	calls := map[string]func(c *Client) (*ConnectClusterResponse, error){
		"POST": func(c *Client) (*ConnectClusterResponse, error) {
			created, err := c.CreateConnectCluster("i1", "c1", connectCreateRequest())
			if err == nil && created.Id != "cc1" {
				t.Errorf("created id = %q, expected cc1", created.Id)
			}
			return nil, err
		},
		"GET": func(c *Client) (*ConnectClusterResponse, error) { return c.GetConnectCluster("i1", "c1", "cc1") },
		"PATCH": func(c *Client) (*ConnectClusterResponse, error) {
			return c.UpdateConnectCluster("i1", "c1", "cc1", map[string]any{"description": "d"})
		},
		"DELETE": func(c *Client) (*ConnectClusterResponse, error) {
			return nil, c.DeleteConnectCluster("i1", "c1", "cc1")
		},
	}
	tests := []struct {
		version string
		answer  string
		paths   map[string]string
	}{
		{withRuntimes, connectRuntimeAnswer, map[string]string{
			"POST": "/runtimes", "GET": "/runtimes/cc1", "PATCH": "/runtimes/cc1", "DELETE": "/runtimes/cc1"}},
		{withoutRuntimes, connectClusterAnswer, map[string]string{
			"POST": perType, "GET": perType + "/cc1", "PATCH": perType + "/cc1", "DELETE": perType + "/cc1"}},
	}
	for _, tt := range tests {
		for method, call := range calls {
			t.Run(tt.version+" "+method, func(t *testing.T) {
				client, seen := platformServer(t, tt.version, http.StatusOK, tt.answer)

				connectCluster, err := call(client)

				if err != nil {
					t.Fatalf("error = %v, expected none", err)
				}
				if seen.method != method || seen.path != tt.paths[method] {
					t.Errorf("request = %s %s, expected %s %s", seen.method, seen.path, method, tt.paths[method])
				}
				if (method == "GET" || method == "PATCH") && !reflect.DeepEqual(connectCluster, wantConnectCluster) {
					t.Errorf("connect cluster = %+v, expected %+v", connectCluster, wantConnectCluster)
				}
			})
		}
	}
}

func TestConnectClusterCreateBodyOnRuntimes(t *testing.T) {
	wantConfig := map[string]any{"connectUrl": "https://connect.example.com", "connectApiAuthentication": "NO_AUTH",
		"authMethod": "MTLS", "connectorVaultUrl": "https://vault.example.com", "connectorVaultPath": "connectors",
		"roleId": "role", "secretId": "secret"}

	t.Run("what has no value is left out", func(t *testing.T) {
		client, seen := platformServer(t, withRuntimes, http.StatusCreated, connectRuntimeAnswer)

		if _, err := client.CreateConnectCluster("i1", "c1", connectCreateRequest()); err != nil {
			t.Fatalf("error = %v, expected none", err)
		}

		want := map[string]any{"type": "CONNECT", "name": "connect", "instanceId": "i1", "clusterId": "c1", "ownerGroupId": "g1", "config": wantConfig}
		if got := jsonFields(t, seen.body); !reflect.DeepEqual(got, want) {
			t.Errorf("body = %v, expected %v", got, want)
		}
	})

	t.Run("the description and the authorized groups are next to config, the rest is in it", func(t *testing.T) {
		client, seen := platformServer(t, withRuntimes, http.StatusCreated, connectRuntimeAnswer)
		request := connectCreateRequest()
		request.Description = "d"
		request.AuthorizedGroupIds = []string{"g2"}
		request.ConnectApiAuthentication, request.ConnectApiUsername, request.ConnectApiPassword = "BASIC_AUTH", "user", "password"
		request.ConnectApiTruststore, request.LogViewerUrl = "pem", "https://logs.example.com"
		request.ConnectorVaultApprolePath, request.ConnectorVaultNamespace = "approle", "ns"

		if _, err := client.CreateConnectCluster("i1", "c1", request); err != nil {
			t.Fatalf("error = %v, expected none", err)
		}

		fields := jsonFields(t, seen.body)
		if fields["description"] != "d" || !reflect.DeepEqual(fields["authorizedGroupIds"], []any{"g2"}) {
			t.Errorf("body = %s, expected the description and the authorized groups", seen.body)
		}
		config, _ := fields["config"].(map[string]any)
		for key, want := range map[string]string{"connectApiAuthentication": "BASIC_AUTH", "connectApiUsername": "user",
			"connectApiPassword": "password", "connectApiTruststore": "pem", "logViewerUrl": "https://logs.example.com",
			"connectorVaultApprolePath": "approle", "connectorVaultNamespace": "ns"} {
			if config[key] != want {
				t.Errorf("config.%s = %v, expected %s", key, config[key], want)
			}
		}
	})
}

// The patch of the provider has the names of the Kafka Connect endpoints. On /runtimes the fields of a
// Kafka Connect cluster go into config, and a null keeps its meaning: it clears the field.
func TestConnectClusterUpdateBodyOnRuntimes(t *testing.T) {
	tests := map[string]struct {
		patch map[string]any
		want  map[string]any
	}{
		"fields of every runtime stay where they are": {
			patch: map[string]any{"description": nil, "ownerGroupId": "g1", "authorizedGroupIds": []string{"g2"}},
			want:  map[string]any{"description": nil, "ownerGroupId": "g1", "authorizedGroupIds": []any{"g2"}},
		},
		"fields of a Kafka Connect cluster go into config": {
			patch: map[string]any{"description": "d", "connectUrl": "https://new.example.com", "logViewerUrl": nil, "roleId": "role", "secretId": "secret"},
			want: map[string]any{"description": "d", "config": map[string]any{"connectUrl": "https://new.example.com",
				"logViewerUrl": nil, "roleId": "role", "secretId": "secret"}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			client, seen := platformServer(t, withRuntimes, http.StatusOK, connectRuntimeAnswer)

			if _, err := client.UpdateConnectCluster("i1", "c1", "cc1", tt.patch); err != nil {
				t.Fatalf("error = %v, expected none", err)
			}

			if got := jsonFields(t, seen.body); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("body = %v, expected %v", got, tt.want)
			}
		})
	}
}

func TestGetConnectClusterOnRuntimesChecksTheTypeAndTheInstanceCluster(t *testing.T) {
	tests := map[string]func(c *Client) (*ConnectClusterResponse, error){
		"another type":     func(c *Client) (*ConnectClusterResponse, error) { return c.GetConnectCluster("i1", "c1", "cc1") },
		"another instance": func(c *Client) (*ConnectClusterResponse, error) { return c.GetConnectCluster("i2", "c1", "cc1") },
		"another cluster":  func(c *Client) (*ConnectClusterResponse, error) { return c.GetConnectCluster("i1", "c2", "cc1") },
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			answer := connectRuntimeAnswer
			if name == "another type" {
				answer = runtimeAnswer
			}
			client, _ := platformServer(t, withRuntimes, http.StatusOK, answer)

			if _, err := call(client); !errors.Is(err, NotFoundError) {
				t.Errorf("error = %v, expected %v", err, NotFoundError)
			}
		})
	}
}

func TestFindConnectClusterByName(t *testing.T) {
	const runtimes = `{"_embedded":{"runtimes":[` +
		`{"id":"cc0","type":"CONNECT","name":"CONNECT","instanceId":"i1","clusterId":"c1"},` +
		`{"id":"cc1","type":"CONNECT","name":"connect","description":"d","url":"https://connect.example.com","instanceId":"i1",` +
		`"clusterId":"c1","ownerGroupId":"g1","ownerGroupName":"A","authorizedGroups":[{"id":"g2","name":"B"}]}]},"page":{"totalPages":1}}`
	const kafkaConnects = `{"_embedded":{"kafkaConnects":[{"id":"cc0","name":"CONNECT"},{"id":"cc1","name":"connect"}]},"page":{"totalPages":1}}`

	// The name filter of /runtimes ignores case; a Kafka Connect cluster is found by its exact name.
	t.Run("on /runtimes it filters on the type, the Instance-Cluster and the name", func(t *testing.T) {
		client, seen := platformServer(t, withRuntimes, http.StatusOK, runtimes)

		found, err := client.FindConnectClusterByName("i1", "c1", "connect")

		if err != nil {
			t.Fatalf("error = %v, expected none", err)
		}
		if seen.path != "/runtimes" {
			t.Errorf("path = %s, expected /runtimes", seen.path)
		}
		for key, want := range map[string]string{"type": "CONNECT", "instanceId": "i1", "clusterId": "c1", "name": "connect"} {
			if got := seen.query.Get(key); got != want {
				t.Errorf("query %s = %q, expected %q", key, got, want)
			}
		}
		want := &ConnectClusterInlineResponse{Id: "cc1", Name: "connect", Description: "d", OwnerGroupId: "g1", OwnerGroupName: "A",
			ConnectUrl: "https://connect.example.com", AuthorizedGroups: []ConnectClusterAuthorizedGroup{{Id: "g2", Name: "B"}}}
		if !reflect.DeepEqual(found, want) {
			t.Errorf("found = %+v, expected %+v", found, want)
		}
	})

	t.Run("before /runtimes it reads the list of the Instance-Cluster", func(t *testing.T) {
		client, seen := platformServer(t, withoutRuntimes, http.StatusOK, kafkaConnects)

		found, err := client.FindConnectClusterByName("i1", "c1", "connect")

		if err != nil || found.Id != "cc1" {
			t.Fatalf("found = %+v, error = %v; expected cc1", found, err)
		}
		if seen.path != "/instances/i1/clusters/c1/kafka-connects" {
			t.Errorf("path = %s, expected the Kafka Connect list of the Instance-Cluster", seen.path)
		}
	})

	for version, answer := range map[string]string{withRuntimes: runtimes, withoutRuntimes: kafkaConnects} {
		t.Run("no Kafka Connect cluster with the name on "+version, func(t *testing.T) {
			client, _ := platformServer(t, version, http.StatusOK, answer)

			if _, err := client.FindConnectClusterByName("i1", "c1", "Connect"); !errors.Is(err, NotFoundError) {
				t.Errorf("error = %v, expected %v", err, NotFoundError)
			}
		})
	}
}
