---
page_title: "Quick start: export your resources with terraform query"
---

This page shows in five steps how to turn resources you made in the Self-Service UI into Terraform
files. You need Terraform 1.14 or newer.

For all filters and details, see [Exporting existing resources with terraform query](export-with-terraform-query.md).

## 1. Make a folder with the provider

Create an empty folder with a file `main.tf`:

```terraform
terraform {
  required_providers {
    axual = {
      source  = "Axual/axual"
      version = ">= 3.3.0" # the first release with terraform query
    }
  }
}

provider "axual" {
  apiurl        = "YOUR_API_URL"       # for example https://self-service.example.com/api
  authurl       = "YOUR_AUTH_URL"      # the token URL of your realm
  realm         = "YOUR_REALM"         # your tenant's short name
  client_id     = "YOUR_SERVICE_ACCOUNT_CLIENT_ID"
  client_secret = "YOUR_SERVICE_ACCOUNT_CLIENT_SECRET"
}
```

Service accounts need Platform Manager 16.0.0 or later. On Platform Manager 15.0.x, sign in with the
deprecated `username` and `password` instead, see the
[Service account authentication guide](service-account-authentication.md).

## 2. Say what to export

In the same folder, create `export.tfquery.hcl`. This one finds the topics and applications of one
team:

```terraform
list "axual_topic" "team" {
  provider = axual
  config {
    owners = "YOUR_GROUP_NAME"
  }
}

list "axual_application" "team" {
  provider = axual
  config {
    owners = "YOUR_GROUP_NAME"
  }
}
```

## 3. See what is found

```shell
terraform init
terraform query
```

Terraform prints one line per resource:

```text
list.axual_topic.team         id=b032a258b08047b0bc52a23e519fef2c   orders
list.axual_application.team   id=6a899c1e793a43e4a6efb087aca25e94   order-service
```

## 4. Write the Terraform files

```shell
terraform query -generate-config-out=generated.tf
```

`generated.tf` now has a `resource` block and an `import` block for every resource found.

## 5. Let Terraform manage them

```shell
terraform plan
terraform apply
```

The plan says `will be imported` for each resource. Nothing is created on the platform; a principal
and a deployment can also show an update the first time, for its private key and `autostart`, in
the Terraform state only. A grant decision shows `+ decision` the first time, because the
configuration sets it. After the apply, `terraform plan` says `No changes`, and the resources are
managed by Terraform.

## Good to know

- Secret values (private keys and connector `configs`) are not exported. Terraform writes
  `null # sensitive`; fill them in before step 5. For a Connector deployment, the plan warns and the apply
  stops with `Missing configs` until you do. Stored connector secrets are not exported either: fill in
  `secret_configs_wo = null # sensitive` too, or the apply stops with `Missing secret_configs_wo`. A
  principal's private key is stored again by the first apply.
- After the import, `terraform destroy` or removing a block deletes the resource on the platform, also
  a user. Use a `removed` block with `lifecycle { destroy = false }` to stop managing it instead.
- Move `generated.tf` away before you run `terraform query` again.
- A list returns at most 100 resources; add `limit = 1000` inside the `list` block for more.
