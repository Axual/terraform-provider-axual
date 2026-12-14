package webclient

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestUnprocessableEntityKeepsTheBody(t *testing.T) {
	for _, version := range []string{withRuntimes, withoutRuntimes} {
		for name, body := range map[string]string{"with body": `{"detail":"missing SMT"}`, "empty body": ""} {
			t.Run(version+" "+name, func(t *testing.T) {
				client, _ := platformServer(t, version, http.StatusUnprocessableEntity, body)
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
}
