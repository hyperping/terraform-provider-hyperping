resource "hyperping_server_tags" "web" {
  server_uuid = "agt_example"
  tags        = { role = "web", env = "production" }
}
