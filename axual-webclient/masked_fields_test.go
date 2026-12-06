package webclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMaskedFieldsPutBodies(t *testing.T) {
	var method, path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method, path, body = r.Method, r.URL.Path, string(raw)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	client := &Client{HTTPClient: srv.Client(), ApiURL: srv.URL}

	// Platform Manager fails with a NullPointerException on a missing list, so an empty one is sent as [].
	if err := client.SetTopicConfigMaskedFields("tc", TopicConfigMaskedFieldsRequest{
		ValueFields: []MaskedField{{Name: "email", IsStrict: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if want := `{"keyFields":[],"valueFields":[{"name":"email","isStrict":true}]}`; method != "PUT" || path != "/stream_configs/tc/fields" || body != want {
		t.Errorf("got %s %s %s, want PUT /stream_configs/tc/fields %s", method, path, body, want)
	}

	if err := client.SetSchemaMaskedFields("s", nil); err != nil {
		t.Fatal(err)
	}
	if want := `{"maskedFields":[]}`; method != "PUT" || path != "/schemas/s/fields" || body != want {
		t.Errorf("got %s %s %s, want PUT /schemas/s/fields %s", method, path, body, want)
	}
}
