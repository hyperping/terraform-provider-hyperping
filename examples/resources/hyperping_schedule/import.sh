# Import an on-call schedule by its UUID. Its rotations are read in (and the
# overrides of the rotations that have some); copy them into the configuration,
# or leave `rotations` out to keep managing them in the dashboard.
terraform import hyperping_schedule.support sch_abc123
