package webclient

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
)

const runtimeAnswer = `{"id":"r1","type":"KSML","name":"ksml","description":"d","instanceId":"i1","clusterId":"c1",` +
	`"ownerGroupId":"g1","ownerGroupName":"A","authorizedGroups":[{"id":"g2","name":"B"}],` +
	`"config":{"url":"https://ksml.example.com","schemaRegistries":[{"type":"CONFLUENT","url":"https://sr.example.com"}]}}`

func jsonFields(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatalf("request body %q: %v", body, err)
	}
	return fields
}

// recordedRequest is what the test server of runtimeServer saw last.
type recordedRequest struct {
	method string
	path   string
	query  url.Values
	body   []byte
}

func runtimeServer(t *testing.T, status int, answer string) (*Client, *recordedRequest) {
	t.Helper()
	seen := &recordedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.method, seen.path, seen.query = r.Method, r.URL.Path, r.URL.Query()
		seen.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return &Client{HTTPClient: srv.Client(), ApiURL: srv.URL}, seen
}

func TestRuntimeCallsUseTheRuntimeEndpoints(t *testing.T) {
	config := map[string]any{"url": "https://ksml.example.com"}
	tests := []struct {
		name       string
		call       func(c *Client) (*RuntimeResponse, error)
		wantMethod string
		wantPath   string
		status     int
	}{
		{name: "create", wantMethod: "POST", wantPath: "/runtimes", status: http.StatusCreated,
			call: func(c *Client) (*RuntimeResponse, error) {
				return c.CreateRuntime(RuntimeCreateRequest{Type: RuntimeTypeKsml, Name: "ksml", Config: config})
			}},
		{name: "get", wantMethod: "GET", wantPath: "/runtimes/r1", status: http.StatusOK,
			call: func(c *Client) (*RuntimeResponse, error) { return c.GetRuntime("r1") }},
		{name: "update", wantMethod: "PATCH", wantPath: "/runtimes/r1", status: http.StatusOK,
			call: func(c *Client) (*RuntimeResponse, error) {
				return c.UpdateRuntime("r1", map[string]any{"config": config})
			}},
		{name: "delete", wantMethod: "DELETE", wantPath: "/runtimes/r1", status: http.StatusNoContent,
			call: func(c *Client) (*RuntimeResponse, error) { return nil, c.DeleteRuntime("r1") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			answer := runtimeAnswer
			if tt.status == http.StatusNoContent {
				answer = ""
			}
			client, seen := runtimeServer(t, tt.status, answer)

			runtime, err := tt.call(client)

			if err != nil {
				t.Fatalf("error = %v, expected none", err)
			}
			if seen.method != tt.wantMethod || seen.path != tt.wantPath {
				t.Errorf("request = %s %s, expected %s %s", seen.method, seen.path, tt.wantMethod, tt.wantPath)
			}
			if tt.wantMethod == "DELETE" {
				return
			}
			if runtime.Uid != "r1" || runtime.Type != RuntimeTypeKsml || runtime.InstanceId != "i1" || runtime.ClusterId != "c1" ||
				runtime.OwnerGroupId != "g1" || runtime.OwnerGroupName != "A" || runtime.Description != "d" ||
				!reflect.DeepEqual(runtime.AuthorizedGroups, []AuthorizedGroup{{Id: "g2", Name: "B"}}) {
				t.Errorf("runtime = %+v, expected the answer mapped", runtime)
			}
			var gotConfig struct {
				Url              string                 `json:"url"`
				SchemaRegistries []SchemaRegistryConfig `json:"schemaRegistries"`
			}
			if err := json.Unmarshal(runtime.Config, &gotConfig); err != nil || gotConfig.Url != "https://ksml.example.com" || len(gotConfig.SchemaRegistries) != 1 {
				t.Errorf("config = %s (error %v), expected the config of the answer", runtime.Config, err)
			}
			if tt.wantMethod == "GET" {
				return
			}
			if got := jsonFields(t, seen.body)["config"]; !reflect.DeepEqual(got, config) {
				t.Errorf("config = %v, expected %v (body %s)", got, config, seen.body)
			}
		})
	}
}

// A create names the type, the instance and the cluster in the body, and leaves out what has no value.
func TestRuntimeCreateRequestBody(t *testing.T) {
	client, seen := runtimeServer(t, http.StatusCreated, runtimeAnswer)

	_, err := client.CreateRuntime(RuntimeCreateRequest{Type: RuntimeTypeFlink, Name: "flink", InstanceId: "i1", ClusterId: "c1",
		OwnerGroupId: "g1", Config: map[string]any{}})
	if err != nil {
		t.Fatalf("error = %v, expected none", err)
	}

	fields := jsonFields(t, seen.body)
	for key, want := range map[string]string{"type": "FLINK", "name": "flink", "instanceId": "i1", "clusterId": "c1", "ownerGroupId": "g1"} {
		if fields[key] != want {
			t.Errorf("%s = %v, expected %s (body %s)", key, fields[key], want, seen.body)
		}
	}
	for _, key := range []string{"description", "authorizedGroupIds"} {
		if _, present := fields[key]; present {
			t.Errorf("%s was sent, expected it left out (body %s)", key, seen.body)
		}
	}
}

func TestListRuntimes(t *testing.T) {
	const page = `{"_embedded":{"runtimes":[{"id":"r1","type":"CONNECT","name":"connect","description":"d",` +
		`"url":"https://connect.example.com","instanceId":"i1","clusterId":"c1","ownerGroupId":"g1","ownerGroupName":"A",` +
		`"authorizedGroups":[{"id":"g2","name":"B"}]}]},"page":{"totalPages":1}}`

	t.Run("the filters are query parameters and the items are mapped", func(t *testing.T) {
		client, seen := runtimeServer(t, http.StatusOK, page)

		runtimes, err := client.ListRuntimes(RuntimeTypeConnect, "i1", "c1", "connect")

		if err != nil {
			t.Fatalf("error = %v, expected none", err)
		}
		if seen.method != "GET" || seen.path != "/runtimes" {
			t.Errorf("request = %s %s, expected GET /runtimes", seen.method, seen.path)
		}
		for key, want := range map[string]string{"type": "CONNECT", "instanceId": "i1", "clusterId": "c1", "name": "connect"} {
			if got := seen.query.Get(key); got != want {
				t.Errorf("query %s = %q, expected %q", key, got, want)
			}
		}
		want := []RuntimeSummary{{Uid: "r1", Type: "CONNECT", Name: "connect", Description: "d", Url: "https://connect.example.com",
			InstanceId: "i1", ClusterId: "c1", OwnerGroupId: "g1", OwnerGroupName: "A", AuthorizedGroups: []AuthorizedGroup{{Id: "g2", Name: "B"}}}}
		if !reflect.DeepEqual(runtimes, want) {
			t.Errorf("runtimes = %+v, expected %+v", runtimes, want)
		}
	})

	// The runtimes list refuses a sort by id, which is what ListAll asks for by default.
	t.Run("the list is sorted by name", func(t *testing.T) {
		client, seen := runtimeServer(t, http.StatusOK, page)

		if _, err := client.ListRuntimes(RuntimeTypeConnect, "", "", ""); err != nil {
			t.Fatalf("error = %v, expected none", err)
		}
		if got := seen.query.Get("sort"); got != "name,asc" {
			t.Errorf("sort = %q, expected name,asc", got)
		}
	})

	t.Run("a filter without a value is left out", func(t *testing.T) {
		client, seen := runtimeServer(t, http.StatusOK, page)

		if _, err := client.ListRuntimes("", "", "", ""); err != nil {
			t.Fatalf("error = %v, expected none", err)
		}
		for _, key := range []string{"type", "instanceId", "clusterId", "name"} {
			if seen.query.Has(key) {
				t.Errorf("query has %s = %q, expected it left out", key, seen.query.Get(key))
			}
		}
	})
}
