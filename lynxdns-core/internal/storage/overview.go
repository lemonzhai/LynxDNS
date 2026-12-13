package storage

// OverviewRetention is the on-disk policy shared by the archive and profile importer.
type OverviewRetention struct {
	Days       int    `json:"retention_days"`
	FirstHour  int64  `json:"first_hour"`
	Generation uint64 `json:"generation,omitempty"`
}

const MaxOverviewRetentionDays = 90
