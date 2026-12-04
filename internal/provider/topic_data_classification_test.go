package provider

import (
	webclient "axual-webclient"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestTopicRequestSendsOnlyKnownLevels(t *testing.T) {
	r := &topicResource{provider: AxualProvider{client: &webclient.Client{ApiURL: "https://pm/api"}}}
	base := topicResourceData{Name: types.StringValue("t"), KeyType: types.StringValue("String"),
		ValueType: types.StringValue("String"), Owners: types.StringValue("g1"), RetentionPolicy: types.StringValue("delete")}

	withLevels := base
	withLevels.Confidentiality = types.StringValue("c1")
	withLevels.Integrity = types.StringValue("i1")
	request, err := createTopicRequestFromData(context.Background(), &withLevels, r)
	if err != nil {
		t.Fatal(err)
	}
	if request.Confidentiality != "https://pm/api/confidentialities/c1" || request.Integrity != "https://pm/api/integrities/i1" {
		t.Errorf("levels = %q, %q", request.Confidentiality, request.Integrity)
	}

	for name, value := range map[string]types.String{"null": types.StringNull(), "unknown": types.StringUnknown()} {
		data := base
		data.Confidentiality = value
		data.Integrity = value
		request, err := createTopicRequestFromData(context.Background(), &data, r)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(request)
		// A level that is sent as null makes Platform Manager fail, and one that is left out is kept.
		if strings.Contains(string(body), "confidentiality") || strings.Contains(string(body), "integrity") {
			t.Errorf("%s levels are sent: %s", name, body)
		}
	}
}

func TestMapTopicLevels(t *testing.T) {
	var topic webclient.TopicResponse
	if err := json.Unmarshal([]byte(`{"uid":"t1","_embedded":{"owners":{"uid":"g1"},
		"confidentiality":{"uid":"c1","level":"secret"},"integrity":{"uid":"i1","level":"high"}}}`), &topic); err != nil {
		t.Fatal(err)
	}
	var data topicResourceData
	mapTopicResponseToData(context.Background(), &data, &topic)
	if data.Confidentiality.ValueString() != "c1" || data.Integrity.ValueString() != "i1" {
		t.Errorf("levels = %s, %s", data.Confidentiality, data.Integrity)
	}

	topic.Embedded.Confidentiality = nil
	topic.Embedded.Integrity = nil
	mapTopicResponseToData(context.Background(), &data, &topic)
	if !data.Confidentiality.IsNull() || !data.Integrity.IsNull() {
		t.Errorf("levels of a topic without levels = %s, %s", data.Confidentiality, data.Integrity)
	}
}

func TestFindDataClassificationLevel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/confidentialities" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("page") == "0" {
			_, _ = w.Write([]byte(`{"_embedded":{"confidentialities":[{"uid":"c1","level":"public"}]},"page":{"totalPages":2}}`))
			return
		}
		_, _ = w.Write([]byte(`{"_embedded":{"confidentialities":[{"uid":"c2","level":"secret","description":"Only the team","color":"#ff0000"}]},"page":{"totalPages":2}}`))
	}))
	t.Cleanup(srv.Close)
	client := &webclient.Client{HTTPClient: srv.Client(), ApiURL: srv.URL}

	level, err := client.FindDataClassificationLevel(webclient.ConfidentialitiesPath, " Secret ")
	if err != nil {
		t.Fatal(err)
	}
	if level == nil || level.Uid != "c2" || level.Description != "Only the team" || level.Color != "#ff0000" {
		t.Errorf("level = %+v", level)
	}

	level, err = client.FindDataClassificationLevel(webclient.ConfidentialitiesPath, "internal")
	if err != nil || level != nil {
		t.Errorf("missing level = %+v, %v", level, err)
	}

	if _, err := client.FindDataClassificationLevel(webclient.IntegritiesPath, "high"); err == nil {
		t.Error("expected an error when the list cannot be read")
	}
}
