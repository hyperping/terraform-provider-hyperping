data "hyperping_maintenance_occurrences" "weekly" {
  timezone   = "Europe/Paris"
  start_date = "2030-03-24T09:00:00+01:00"
  end_date   = "2030-03-24T10:00:00+01:00"
  until_date = "2030-04-14"
  every      = "week"
}

resource "hyperping_maintenance" "weekly" {
  for_each   = data.hyperping_maintenance_occurrences.weekly.windows
  name       = "Database ${each.key}"
  monitors   = ["mon_example"]
  timezone   = data.hyperping_maintenance_occurrences.weekly.timezone
  start_date = each.value.start_date
  end_date   = each.value.end_date
}

# terraform import 'hyperping_maintenance.weekly["2030-03-24"]' mw_example
