package provider

import (
	webclient "axual-webclient"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	custom_validator "axual.com/terraform-provider-axual/internal/custom-validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// A delete that loses the cascade's optimistic lock is retried this many times before the error is
// reported. The revocation of the access grants it collides with settles in a few seconds.
const (
	applicationDeleteAttempts = 5
	applicationDeleteDelay    = 3 * time.Second
)

var _ resource.Resource = &applicationResource{}
var _ resource.ResourceWithImportState = &applicationResource{}

func NewApplicationResource(provider AxualProvider) resource.Resource {
	return &applicationResource{
		provider: provider,
	}
}

type applicationResource struct {
	provider AxualProvider
}

type ApplicationResourceData struct {
	Name             types.String `tfsdk:"name"`
	ShortName        types.String `tfsdk:"short_name"`
	Description      types.String `tfsdk:"description"`
	ApplicationType  types.String `tfsdk:"application_type"`
	ApplicationClass types.String `tfsdk:"application_class"`
	ApplicationId    types.String `tfsdk:"application_id"`
	Type             types.String `tfsdk:"type"`
	Owners           types.String `tfsdk:"owners"`
	Viewers          types.Set    `tfsdk:"viewers"`
	Visibility       types.String `tfsdk:"visibility"`
	Id               types.String `tfsdk:"id"`
}

func (r *applicationResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application"
}

func (r *applicationResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "An application is responsible for producing and/or consuming data on a topic, whether it is a Java or .NET app or a connector.",
		Attributes: map[string]schema.Attribute{
			"application_type": schema.StringAttribute{
				MarkdownDescription: "Axual Application type. Possible values are Custom, Connector, Ksml, or FLINK_SQL.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf("Custom", "Connector", "Ksml", "FLINK_SQL"),
				},
			},
			"application_id": schema.StringAttribute{
				MarkdownDescription: "The Application ID of the Application, usually a fully qualified class name. Must be unique when the tenant requires unique consumer groups. The application ID, used in logging and to determine the consumer group (if applicable). Read more: https://docs.axual.io/axual/2026.1/self-service/application-management.html#app-id",
				Required:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the Application. Must be unique. 3 to 100 characters. Only letters, digits and the special characters `_`, `-`, `.` and ` ` are valid, and it must start with a letter or digit.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, 100),
					stringvalidator.RegexMatches(regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\- ]*$`), "can only contain letters, numbers, dots, dashes and underscores and cannot begin with an underscore, dot or dash"),
				},
			},
			"short_name": schema.StringAttribute{
				MarkdownDescription: "Application short name. Unique human-readable name for the application. Only lower case letters, digits and `_`, 3 to 60 characters, not starting with `_`. Must be unique.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, 60),
					stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9][a-z0-9_]*$`), "can only contain lowercase letters, numbers, and underscores and cannot begin with an underscore"),
				},
			},
			"owners": schema.StringAttribute{
				MarkdownDescription: "Application Owner",
				Required:            true,
			},
			"viewers": schema.SetAttribute{
				MarkdownDescription: "Application Viewer Groups define which Groups are authorized to View Application Configuration, regardless of ownership and visibility. Read more: https://docs.axual.io/axual/2026.1/self-service/user-group-management.html#viewer-groups",
				Optional:            true,
				ElementType:         types.StringType,
				Validators: []validator.Set{
					custom_validator.NewNonEmptySetValidator(),
				},
			},
			"type": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "If application_type is Custom, type can be: Java, Kafka Streams, Pega, SAP, DotNet, Bridge, Python, KSML, Other. If application_type is Connector, type is required: SINK or SOURCE. If application_type is Ksml, this field must be null/omitted. If application_type is FLINK_SQL, leave it out. Use 'Other' when the desired application type is not available in the predefined list.",
				Validators: []validator.String{
					stringvalidator.OneOf("Java", "Kafka Streams", "Pega", "SAP", "DotNet", "Bridge", "Python", "KSML", "Other", "SINK", "SOURCE"),
					custom_validator.NewKsmlApplicationTypeValidator(),
				},
			},
			"application_class": schema.StringAttribute{
				MarkdownDescription: "The application's plugin class. Required if application_type is Connector. For example com.couchbase.connect.kafka.CouchbaseSinkConnector. All available application plugin class names, pluginTypes and pluginConfigs listed here- GET: /api/connect_plugins?page=0&size=9999&sort=pluginClass and in Axual Connect Docs: https://docs.axual.io/connect/Axual-Connect/connect-plugins-catalog/connect-plugins-catalog.html",
				Optional:            true,
			},
			"visibility": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Application Visibility. Defines the visibility of this application. Possible values are Public and Private. Set the visibility to “Private” if you don’t want your application to end up in overviews such as the topic graph. Read more: https://docs.axual.io/axual/2026.1/self-service/application-management.html#app-visibility",
				Validators: []validator.String{
					stringvalidator.OneOf("Public", "Private"),
				},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Application Description. A short summary describing the application",
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 200),
				},
			},
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Application unique identifier",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *applicationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ApplicationResourceData

	diags := req.Config.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	ApplicationRequest, err := createApplicationRequestFromData(ctx, &data, *r)
	if err != nil {
		resp.Diagnostics.AddError("Error creating CREATE request struct for application resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	Application, err := r.provider.client.CreateApplication(ApplicationRequest)
	if err != nil {
		resp.Diagnostics.AddError("CREATE request error for application resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}

	mapApplicationResponseToData(ctx, &data, Application)
	tflog.Info(ctx, "created Application")

	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *applicationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ApplicationResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	Application, err := r.provider.client.GetApplication(data.Id.ValueString())
	if err != nil {
		if errors.Is(err, webclient.NotFoundError) {
			tflog.Warn(ctx, fmt.Sprintf("Application not found. Id: %s", data.Id.ValueString()))
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read Application, got error: %s", err))
		}
		return
	}

	tflog.Info(ctx, "During READ, mapping the resource")
	mapApplicationResponseToData(ctx, &data, Application)

	tflog.Info(ctx, "During READ, saving the resource to state")
	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *applicationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ApplicationResourceData

	diags := req.Plan.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)
	tflog.Error(ctx, fmt.Sprintf("Application  %q", data))

	if resp.Diagnostics.HasError() {
		return
	}

	ApplicationRequest, err := createApplicationRequestFromData(ctx, &data, *r)
	if err != nil {
		resp.Diagnostics.AddError("Error creating UPDATE request struct for application resource", fmt.Sprintf("Error message: %s", err.Error()))
		return
	}
	Application, err := r.provider.client.UpdateApplication(data.Id.ValueString(), ApplicationRequest)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update Application, got error: %s", err)+shortNameHint(err))
		return
	}

	mapApplicationResponseToData(ctx, &data, Application)

	diags = resp.State.Set(ctx, &data)
	resp.Diagnostics.Append(diags...)
}

func (r *applicationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ApplicationResourceData

	diags := req.State.Get(ctx, &data)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	// The delete cascades over just-revoked access grants and can lose the optimistic lock (409, or
	// 403 OptimisticLocking). That conflict is transient, so it is retried.
	err := RetryIfJittered(ctx, applicationDeleteAttempts, applicationDeleteDelay, isConflict, func() error {
		err := r.provider.client.DeleteApplication(data.Id.ValueString())
		if isConflict(err) {
			tflog.Info(ctx, fmt.Sprintf("Application %s could not be deleted yet (%s)", data.Id.ValueString(), err))
		}
		return err
	})
	if err = ignoreGone(err); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete Application, got error: %s", err))
		return
	}
}

// shortNameLocked is in the 400 that Platform Manager answers when the short name of an application
// with principals, credentials or deployments is changed.
const shortNameLocked = "ShortName cannot be edited"

// shortNameHint returns how to change the short name in one apply when err is that refusal, and ""
// otherwise.
func shortNameHint(err error) string {
	var httpErr *webclient.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadRequest || !strings.Contains(httpErr.Body, shortNameLocked) {
		return ""
	}
	return "\n\nTo change short_name in one apply, add lifecycle { replace_triggered_by = [axual_application.<name>.short_name] } " +
		"to the principals, credentials and deployments of this application. With access grants, read \"Changing short_name\" " +
		"in the axual_application documentation first."
}

func (r *applicationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importByIDOrKey(ctx, req, resp, importByNamePrefix, func(key string) (string, error) {
		return findApplicationIDByName(r.provider.client, key)
	})
}

func createApplicationRequestFromData(ctx context.Context, data *ApplicationResourceData, r applicationResource) (webclient.ApplicationRequest, error) {
	// mandatory fields
	rawOwners, err := data.Owners.ToTerraformValue(ctx)
	if err != nil {
		return webclient.ApplicationRequest{}, err
	}
	var owners string
	err = rawOwners.As(&owners)
	if err != nil {
		return webclient.ApplicationRequest{}, err
	}
	owners = fmt.Sprintf("%s/groups/%v", r.provider.client.ApiURL, owners)

	viewers := []string{}
	if !data.Viewers.IsNull() {
		var viewerUIDs []string
		diags := data.Viewers.ElementsAs(ctx, &viewerUIDs, false)
		if diags.HasError() {
			return webclient.ApplicationRequest{}, fmt.Errorf("failed to extract viewers: %v", diags)
		}

		for _, viewer := range viewerUIDs {
			fullURL := fmt.Sprintf("%s/groups/%v", r.provider.client.ApiURL, viewer)
			viewers = append(viewers, fullURL)
		}
	}

	ApplicationRequest := webclient.ApplicationRequest{
		Name:            data.Name.ValueString(),
		ApplicationType: data.ApplicationType.ValueString(),
		ApplicationId:   data.ApplicationId.ValueString(),
		ShortName:       data.ShortName.ValueString(),
		Owners:          owners,
		Viewers:         viewers,
		Visibility:      data.Visibility.ValueString(),
	}

	// optional fields
	if !data.Type.IsNull() {
		ApplicationRequest.Type = data.Type.ValueString()
	}

	if !data.Description.IsNull() {
		ApplicationRequest.Description = data.Description.ValueString()
	}

	if !data.ApplicationClass.IsNull() {
		ApplicationRequest.ApplicationClass = data.ApplicationClass.ValueString()
	}

	tflog.Info(ctx, fmt.Sprintf("Successfully created Application request %+v", ApplicationRequest))
	return ApplicationRequest, nil
}

func mapApplicationResponseToData(_ context.Context, data *ApplicationResourceData, application *webclient.ApplicationResponse) {
	data.Id = types.StringValue(application.Uid)
	data.ApplicationType = types.StringValue(application.ApplicationType)
	data.ApplicationId = types.StringValue(application.ApplicationId)
	data.Name = types.StringValue(application.Name)
	data.ShortName = types.StringValue(application.ShortName)
	owners := types.StringValue(application.Owners.Uid)
	data.Owners = types.StringValue(owners.ValueString())
	data.Visibility = types.StringValue(application.Visibility)

	// optional fields
	if application.Type == "" {
		data.Type = types.StringNull()
	} else {
		data.Type = types.StringValue(application.Type)
	}

	if application.Description == "" {
		data.Description = types.StringNull()
	} else {
		data.Description = types.StringValue(application.Description)
	}
	if application.ApplicationClass == "" {
		data.ApplicationClass = types.StringNull()
	} else {
		data.ApplicationClass = types.StringValue(application.ApplicationClass)
	}

	if application.Embedded.Viewers == nil || len(application.Embedded.Viewers) == 0 {
		data.Viewers = types.SetNull(types.StringType)
	} else {
		viewerSet := make([]attr.Value, len(application.Embedded.Viewers))
		for i, viewer := range application.Embedded.Viewers {
			viewerSet[i] = types.StringValue(viewer.Uid)
		}
		data.Viewers, _ = types.SetValue(types.StringType, viewerSet)
	}
}
