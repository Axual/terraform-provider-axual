package webclient

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

const (
	withRuntimes    = "16.1.0-SNAPSHOT" // Platform Manager master, released as 17.0.0
	withoutRuntimes = "16.0.5"
)

// platformServer is a Platform Manager of the given version: GET /info answers it, and every other
// request is recorded and answered with status and answer. Without a version, GET /info answers 404.
func platformServer(t *testing.T, version string, status int, answer string) (*Client, *recordedRequest) {
	t.Helper()
	seen := &recordedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/info" {
			if version == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"version":"` + version + `"}`))
			return
		}
		seen.method, seen.path, seen.query = r.Method, r.URL.Path, r.URL.Query()
		seen.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return &Client{HTTPClient: srv.Client(), ApiURL: srv.URL}, seen
}

const flinkRuntimeAnswer = `{"id":"f1","type":"FLINK","name":"flink","description":"d","instanceId":"i1","clusterId":"c1",` +
	`"ownerGroupId":"g1","ownerGroupName":"A","authorizedGroups":[{"id":"g2","name":"B"}],` +
	`"config":{"url":"https://vvp.example.com","workspace":"w","namespace":"n","deploymentTarget":"t","apiToken":null,` +
	`"schemaRegistries":[{"type":"CONFLUENT","url":"https://sr.example.com"}]}}`

const flinkClusterAnswer = `{"id":"f1","name":"flink","description":"d","url":"https://vvp.example.com","workspace":"w",` +
	`"namespace":"n","deploymentTarget":"t","ownerGroupId":"g1","ownerGroupName":"A","authorizedGroups":[{"id":"g2","name":"B"}],` +
	`"schemaRegistries":[{"type":"CONFLUENT","url":"https://sr.example.com"}]}`

var wantFlinkCluster = &FlinkClusterResponse{
	Uid: "f1", Name: "flink", Description: "d", Url: "https://vvp.example.com", Workspace: "w", Namespace: "n",
	DeploymentTarget: "t", OwnerGroupId: "g1", OwnerGroupName: "A",
	AuthorizedGroups: []AuthorizedGroup{{Id: "g2", Name: "B"}},
	SchemaRegistries: []SchemaRegistryConfig{{Type: "CONFLUENT", Url: "https://sr.example.com"}},
}

func flinkRequest() FlinkClusterRequest {
	return FlinkClusterRequest{Name: "flink", Url: "https://vvp.example.com", Workspace: "w", Namespace: "n",
		DeploymentTarget: "t", ApiToken: "secret", OwnerGroupId: "g1"}
}

// Platform Manager 17.0.0 serves Flink Clusters on /runtimes, an older one only on the endpoints of an
// Instance-Cluster. Both answers map to the same FlinkClusterResponse.
func TestFlinkClusterCallsFollowThePlatformManagerVersion(t *testing.T) {
	calls := map[string]func(c *Client) (*FlinkClusterResponse, error){
		"POST": func(c *Client) (*FlinkClusterResponse, error) {
			return c.CreateFlinkCluster("i1", "c1", flinkRequest())
		},
		"GET": func(c *Client) (*FlinkClusterResponse, error) { return c.GetFlinkCluster("i1", "c1", "f1") },
		"PATCH": func(c *Client) (*FlinkClusterResponse, error) {
			return c.UpdateFlinkCluster("i1", "c1", "f1", flinkRequest())
		},
		"DELETE": func(c *Client) (*FlinkClusterResponse, error) { return nil, c.DeleteFlinkCluster("i1", "c1", "f1") },
	}
	tests := []struct {
		version string
		answer  string
		paths   map[string]string
	}{
		{withRuntimes, flinkRuntimeAnswer, map[string]string{
			"POST": "/runtimes", "GET": "/runtimes/f1", "PATCH": "/runtimes/f1", "DELETE": "/runtimes/f1"}},
		{withoutRuntimes, flinkClusterAnswer, map[string]string{
			"POST": "/instances/i1/clusters/c1/flink-clusters", "GET": "/instances/i1/clusters/c1/flink-clusters/f1",
			"PATCH": "/instances/i1/clusters/c1/flink-clusters/f1", "DELETE": "/instances/i1/clusters/c1/flink-clusters/f1"}},
	}
	for _, tt := range tests {
		for method, call := range calls {
			t.Run(tt.version+" "+method, func(t *testing.T) {
				client, seen := platformServer(t, tt.version, http.StatusOK, tt.answer)

				flinkCluster, err := call(client)

				if err != nil {
					t.Fatalf("error = %v, expected none", err)
				}
				if seen.method != method || seen.path != tt.paths[method] {
					t.Errorf("request = %s %s, expected %s %s", seen.method, seen.path, method, tt.paths[method])
				}
				if method != "DELETE" && !reflect.DeepEqual(flinkCluster, wantFlinkCluster) {
					t.Errorf("flink cluster = %+v, expected %+v", flinkCluster, wantFlinkCluster)
				}
			})
		}
	}
}

func TestFlinkClusterBodiesOnRuntimes(t *testing.T) {
	wantConfig := map[string]any{"url": "https://vvp.example.com", "workspace": "w", "namespace": "n",
		"deploymentTarget": "t", "apiToken": "secret", "schemaRegistries": []any{}}

	t.Run("a create names the type and the Instance-Cluster, and has the fields of a Flink Cluster in config", func(t *testing.T) {
		client, seen := platformServer(t, withRuntimes, http.StatusCreated, flinkRuntimeAnswer)

		if _, err := client.CreateFlinkCluster("i1", "c1", flinkRequest()); err != nil {
			t.Fatalf("error = %v, expected none", err)
		}

		want := map[string]any{"type": "FLINK", "name": "flink", "instanceId": "i1", "clusterId": "c1", "ownerGroupId": "g1", "config": wantConfig}
		if got := jsonFields(t, seen.body); !reflect.DeepEqual(got, want) {
			t.Errorf("body = %v, expected %v", got, want)
		}
	})

	// /runtimes keeps the stored Schema Registries for a null, so none is an empty list. A description
	// without a value is an explicit null, which clears it. The name is fixed and not sent.
	t.Run("an update clears what has no value", func(t *testing.T) {
		client, seen := platformServer(t, withRuntimes, http.StatusOK, flinkRuntimeAnswer)

		if _, err := client.UpdateFlinkCluster("i1", "c1", "f1", flinkRequest()); err != nil {
			t.Fatalf("error = %v, expected none", err)
		}

		want := map[string]any{"description": nil, "ownerGroupId": "g1", "config": wantConfig}
		if got := jsonFields(t, seen.body); !reflect.DeepEqual(got, want) {
			t.Errorf("body = %v, expected %v", got, want)
		}
	})

	// A token that is sent is always a change, which only a Platform Admin may make.
	t.Run("an update without a token leaves it out", func(t *testing.T) {
		client, seen := platformServer(t, withRuntimes, http.StatusOK, flinkRuntimeAnswer)
		request := flinkRequest()
		request.ApiToken = ""
		request.AuthorizedGroupIds = &[]string{"g2"}
		request.SchemaRegistries = &[]SchemaRegistryConfig{{Type: "CONFLUENT", Url: "https://sr.example.com"}}

		if _, err := client.UpdateFlinkCluster("i1", "c1", "f1", request); err != nil {
			t.Fatalf("error = %v, expected none", err)
		}

		fields := jsonFields(t, seen.body)
		config, _ := fields["config"].(map[string]any)
		if _, sent := config["apiToken"]; sent {
			t.Errorf("apiToken was sent, expected it left out (body %s)", seen.body)
		}
		if !reflect.DeepEqual(fields["authorizedGroupIds"], []any{"g2"}) ||
			!reflect.DeepEqual(config["schemaRegistries"], []any{map[string]any{"type": "CONFLUENT", "url": "https://sr.example.com"}}) {
			t.Errorf("body = %s, expected the authorized groups and the schema registries", seen.body)
		}
	})
}

// The endpoints of an Instance-Cluster keep their body: a null clears the Schema Registries there.
func TestFlinkClusterBodyBeforeRuntimes(t *testing.T) {
	client, seen := platformServer(t, withoutRuntimes, http.StatusOK, flinkClusterAnswer)

	if _, err := client.UpdateFlinkCluster("i1", "c1", "f1", flinkRequest()); err != nil {
		t.Fatalf("error = %v, expected none", err)
	}

	want := map[string]any{"name": "flink", "description": nil, "url": "https://vvp.example.com", "workspace": "w",
		"namespace": "n", "deploymentTarget": "t", "apiToken": "secret", "schemaRegistries": nil, "ownerGroupId": "g1"}
	if got := jsonFields(t, seen.body); !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v, expected %v", got, want)
	}
}

// /runtimes/{id} finds a runtime by its id alone. A runtime of another type, or on another
// Instance-Cluster, is not the Flink Cluster that was asked for.
func TestGetFlinkClusterOnRuntimesChecksTheTypeAndTheInstanceCluster(t *testing.T) {
	tests := map[string]func(c *Client) (*FlinkClusterResponse, error){
		"another type":     func(c *Client) (*FlinkClusterResponse, error) { return c.GetFlinkCluster("i1", "c1", "f1") },
		"another instance": func(c *Client) (*FlinkClusterResponse, error) { return c.GetFlinkCluster("i2", "c1", "f1") },
		"another cluster":  func(c *Client) (*FlinkClusterResponse, error) { return c.GetFlinkCluster("i1", "c2", "f1") },
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			answer := flinkRuntimeAnswer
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

// A version that cannot be read is an error of its own. It never looks like a Flink Cluster that is
// gone, which would remove the Flink Cluster from the Terraform state.
func TestFlinkClusterCallsFailWhenTheVersionCannotBeRead(t *testing.T) {
	client, seen := platformServer(t, "", http.StatusOK, flinkClusterAnswer)

	_, err := client.GetFlinkCluster("i1", "c1", "f1")

	if err == nil || errors.Is(err, NotFoundError) {
		t.Errorf("error = %v, expected an error that is not %v", err, NotFoundError)
	}
	if seen.method != "" {
		t.Errorf("request = %s %s, expected none", seen.method, seen.path)
	}
}
