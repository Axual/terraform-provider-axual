package webclient

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// versionServer answers GET /info with version and counts the calls. An empty version answers 500.
func versionServer(t *testing.T, version *string) (*Client, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/info" {
			t.Errorf("request = %s, expected /info", r.URL.Path)
		}
		calls++
		if *version == "" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"version":"` + *version + `"}`))
	}))
	t.Cleanup(srv.Close)
	return &Client{HTTPClient: srv.Client(), ApiURL: srv.URL}, &calls
}

func TestGetPlatformVersionAsksOnce(t *testing.T) {
	version := "16.0.3"
	client, calls := versionServer(t, &version)

	for range 3 {
		got, err := client.GetPlatformVersion()
		if err != nil || got != "16.0.3" {
			t.Fatalf("version = %q, error = %v; expected 16.0.3", got, err)
		}
	}
	if *calls != 1 {
		t.Errorf("GET /info was called %d times, expected 1", *calls)
	}
}

func TestGetPlatformVersionAsksAgainAfterAFailure(t *testing.T) {
	version := ""
	client, calls := versionServer(t, &version)

	if _, err := client.GetPlatformVersion(); err == nil {
		t.Fatal("error = nil, expected the failure of GET /info")
	}
	version = "17.0.0"
	got, err := client.GetPlatformVersion()
	if err != nil || got != "17.0.0" {
		t.Errorf("version = %q, error = %v; expected 17.0.0", got, err)
	}
	if *calls != 2 {
		t.Errorf("GET /info was called %d times, expected 2", *calls)
	}
}

func TestUsesRuntimes(t *testing.T) {
	for version, want := range map[string]bool{
		"15.0.4":          false,
		"16.0.3":          false,
		"16.1.0-SNAPSHOT": true,
		"17.0.0":          true,
		"18.2.1":          true,
	} {
		t.Run(version, func(t *testing.T) {
			client, _ := versionServer(t, &version)
			got, err := client.usesRuntimes()
			if err != nil || got != want {
				t.Errorf("usesRuntimes = %t, error = %v; expected %t", got, err, want)
			}
		})
	}

	t.Run("a version that cannot be read is an error", func(t *testing.T) {
		version := ""
		client, _ := versionServer(t, &version)
		if _, err := client.usesRuntimes(); err == nil {
			t.Error("error = nil, expected the failure of GET /info")
		}
	})
}
