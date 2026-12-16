resource "hyperping_server_install_token" "web" {
  name               = "Web provisioning"
  default_group_name = "Web"
}

# The generated token is sensitive and is stored in Terraform state.
