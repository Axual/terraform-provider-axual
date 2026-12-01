package webclient

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnprocessableEntityKeepsTheBody(t *testing.T) {
	for name, body := range map[string]string{"with body": `{"detail":"missing SMT"}`, "empty body": ""} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			client := &Client{HTTPClient: srv.Client(), ApiURL: srv.URL}
			err := client.DeleteConnectCluster("i", "c", "k")
			if !errors.Is(err, UnprocessableEntityError) {
				t.Fatalf("err = %v, expected it to wrap UnprocessableEntityError", err)
			}
			if body != "" && !strings.Contains(err.Error(), "missing SMT") {
				t.Errorf("err = %q, expected the body in it", err)
			}
		})
	}
}
