resource "axual_schema_masked_fields" "value" {
  schema = axual_schema_version.test_value_v1.schema_id
  fields = {
    "gitops1" = { strict = false }
  }
}
