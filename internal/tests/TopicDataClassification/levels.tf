data "axual_confidentiality_level" "a" {
  name = "TF-Test-Conf-A"
}

data "axual_confidentiality_level" "b" {
  name = "tf-test-conf-b"
}

data "axual_integrity_level" "a" {
  name = "tf-test-int-a"
}

data "axual_integrity_level" "b" {
  name = "tf-test-int-b"
}
