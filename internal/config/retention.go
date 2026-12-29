package config

import "time"

// RetentionDays is the user-facing retention configuration stored in settings.
type RetentionDays struct {
	RawDays          int     `json:"raw_days"`
	OneMinDays       int     `json:"one_min_days"`
	FifteenMinDays   int     `json:"fifteen_min_days"`
	HourlyDays       int     `json:"hourly_days"`
	LogsDays         int     `json:"logs_days"`
	ProcessesDays    int     `json:"processes_days"`
	IncidentsDays    int     `json:"incidents_days"`
	StorageCeilingGB float64 `json:"storage_ceiling_gb"`
}

func (c Config) DefaultRetentionDays() RetentionDays {
	return RetentionDays{
		RawDays:          int(c.RawRetention.Hours() / 24),
		OneMinDays:       int(c.OneMinRetention.Hours() / 24),
		FifteenMinDays:   int(c.FifteenRetention.Hours() / 24),
		HourlyDays:       int(c.HourlyRetention.Hours() / 24),
		LogsDays:         int(c.LogRetention.Hours() / 24),
		ProcessesDays:    int(c.ProcessRetention.Hours() / 24),
		IncidentsDays:    int(c.IncidentRetention.Hours() / 24),
		StorageCeilingGB: 0,
	}
}

// Durations converts retention days to time.Duration values.
func (r RetentionDays) Durations() (raw, oneMin, fifteen, hourly, logs, processes, incidents time.Duration) {
	day := 24 * time.Hour
	return time.Duration(r.RawDays) * day, time.Duration(r.OneMinDays) * day, time.Duration(r.FifteenMinDays) * day,
		time.Duration(r.HourlyDays) * day, time.Duration(r.LogsDays) * day, time.Duration(r.ProcessesDays) * day,
		time.Duration(r.IncidentsDays) * day
}
