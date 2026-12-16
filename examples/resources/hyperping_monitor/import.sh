# Import a monitor using its UUID
terraform import hyperping_monitor.example "monitor-uuid-here"

# A browser check imports the same way: its script and the names of its env
# variables are read in and compared; the values are never returned, so an
# entry left without `value` keeps the value stored in Hyperping.
terraform import hyperping_monitor.checkout "mon_browser123"
