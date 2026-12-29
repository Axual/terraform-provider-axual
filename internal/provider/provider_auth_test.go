package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestConfigureWithPreissuedAccessToken(t *testing.T) {
	for _, name := range []string{
		"AXUAL_ACCESS_TOKEN", "AXUAL_ACCESS_TOKEN_FILE", "AXUAL_CLIENT_ID",
		"AXUAL_CLIENT_SECRET", "AXUAL_OIDC_TOKEN", "AXUAL_OIDC_TOKEN_FILE",
		"AXUAL_AUTH_USERNAME", "AXUAL_AUTH_PASSWORD",
	} {
		t.Setenv(name, "")
	}

	for _, input := range []string{"access_token", "access_token_file", "AXUAL_ACCESS_TOKEN_FILE"} {
		t.Run(input, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer external-token" {
					t.Errorf("Authorization = %q", got)
				}
			}))
			defer api.Close()

			p := &AxualProvider{}
			ctx := context.Background()
			var schema provider.SchemaResponse
			p.Schema(ctx, provider.SchemaRequest{}, &schema)
			object := schema.Schema.Type().TerraformType(ctx).(tftypes.Object)
			values := make(map[string]tftypes.Value, len(object.AttributeTypes))
			for name, typ := range object.AttributeTypes {
				values[name] = tftypes.NewValue(typ, nil)
			}
			values["apiurl"] = tftypes.NewValue(tftypes.String, api.URL)
			values["realm"] = tftypes.NewValue(tftypes.String, "acme")

			if input == "access_token" {
				values[input] = tftypes.NewValue(tftypes.String, "external-token")
			} else {
				path := filepath.Join(t.TempDir(), "access-token")
				if err := os.WriteFile(path, []byte("external-token\n"), 0600); err != nil {
					t.Fatal(err)
				}
				if input == "AXUAL_ACCESS_TOKEN_FILE" {
					t.Setenv(input, path)
				} else {
					values[input] = tftypes.NewValue(tftypes.String, path)
				}
			}

			var configured provider.ConfigureResponse
			p.Configure(ctx, provider.ConfigureRequest{
				Config: tfsdk.Config{Schema: schema.Schema, Raw: tftypes.NewValue(object, values)},
			}, &configured)
			if configured.Diagnostics.HasError() {
				t.Fatalf("Configure without authurl: %v", configured.Diagnostics)
			}
			resp, err := p.client.HTTPClient.Get(api.URL)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
		})
	}
}
