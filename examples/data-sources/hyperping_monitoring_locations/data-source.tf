data "hyperping_monitoring_locations" "active" {
  live = true
}

output "available_regions" {
  value = data.hyperping_monitoring_locations.active.ids
}
