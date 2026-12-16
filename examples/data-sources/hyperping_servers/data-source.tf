data "hyperping_servers" "web" {
  tag    = "role:web"
  status = "online"

  lifecycle {
    postcondition {
      condition     = !self.truncated
      error_message = "Narrow the group or tag filter to retrieve every server."
    }
  }
}
