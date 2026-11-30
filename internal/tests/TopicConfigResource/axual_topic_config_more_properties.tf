resource "axual_topic_config" "tf-topic-config" {
  partitions = 1
  retention_time = 864001
  topic = axual_topic.tf-test-topic.id
  environment = axual_environment.tf-test-env.id
  properties = {"compression.type"="lz4", "delete.retention.ms"="86400000", "segment.bytes"="104857600", "message.timestamp.before.max.ms"="3600000"}
}
