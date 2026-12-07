resource "axual_schema_version" "masking_v1" {
  body        = file("avro-schemas/masking_test_v1.avsc")
  version     = "1.0.0"
  description = "Schema for the masked fields tests"
}

resource "axual_schema_version" "masking_v2" {
  body        = file("avro-schemas/masking_test_v2.avsc")
  version     = "2.0.0"
  description = "Schema for the masked fields tests"
  depends_on  = [axual_schema_version.masking_v1]
}

resource "axual_schema_masked_fields" "test" {
  schema = axual_schema_version.masking_v1.schema_id
  fields = {
    "email"       = { strict = true }
    "address.zip" = {}
  }
}
