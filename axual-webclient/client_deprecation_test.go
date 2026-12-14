package webclient

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An answer with a Deprecation header is logged with the method and the path, so a run shows which calls
// to move to a newer endpoint. The query can hold names and is left out.
func TestDeprecatedCallIsLogged(t *testing.T) {
	for name, deprecated := range map[string]bool{"deprecated": true, "current": false} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if deprecated {
					w.Header().Set("Deprecation", "true")
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()
			var logged bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&logged)
			defer log.SetOutput(previous)
			client := &Client{HTTPClient: srv.Client(), ApiURL: srv.URL}

			if err := client.RequestAndMap("GET", srv.URL+"/instances/i1/clusters/c1/kafka-connects?name=secret", nil, nil, nil); err != nil {
				t.Fatalf("error = %v, expected none", err)
			}

			const want = "[WARN] Deprecated Platform Manager call: GET /instances/i1/clusters/c1/kafka-connects"
			if got := strings.Contains(logged.String(), want); got != deprecated {
				t.Errorf("log = %q, has the deprecation line = %t, expected %t", logged.String(), got, deprecated)
			}
			if strings.Contains(logged.String(), "secret") {
				t.Errorf("log = %q, expected no query in it", logged.String())
			}
		})
	}
}
