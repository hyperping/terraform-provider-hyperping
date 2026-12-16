# Basic incident
resource "hyperping_incident" "example" {
  title              = "API Performance Degradation"
  text               = "We are investigating reports of slow API response times."
  title_translations = { fr = "Ralentissement de l’API" }
  text_translations  = { fr = "Nous examinons les temps de réponse de l’API." }
  type               = "incident"
  status_pages       = ["sp_example"]
}

# Full incident with all options
resource "hyperping_incident" "outage" {
  title               = "Database Connectivity Issues"
  text                = "Our database cluster is experiencing connectivity problems. We are working to restore service."
  type                = "outage"
  status_pages        = ["sp_example"]
  affected_components = ["comp_database", "comp_api"]
}

# Output incident details
output "incident_id" {
  description = "The ID of the created incident"
  value       = "inci_example"
}

output "incident_date" {
  description = "When the incident was created"
  value       = hyperping_incident.example.date
}
