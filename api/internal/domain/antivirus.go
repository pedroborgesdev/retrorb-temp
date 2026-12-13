package domain

// Antivirus scan states stored inside retrorb.json and streamed on download tasks.
const (
	AVStatusPending      = "pending"
	AVStatusScanning     = "scanning"
	AVStatusClean        = "clean"
	AVStatusInfected     = "infected"
	AVStatusQuarantined  = "quarantined"
	AVStatusAcceptedRisk = "accepted_risk"
	AVStatusInconclusive = "inconclusive"
	AVStatusError        = "error"
)

// AntivirusReport describes the security verification outcome for an installed ROM file.
type AntivirusReport struct {
	Status          string  `json:"status"`
	ThreatName      *string `json:"threat_name,omitempty"`
	Engine          string  `json:"engine,omitempty"`
	EngineVersion   string  `json:"engine_version,omitempty"`
	DatabaseVersion string  `json:"database_version,omitempty"`
	SHA256          string  `json:"sha256,omitempty"`
	ScanDurationMs  int64   `json:"scan_duration_ms,omitempty"`
	ScanComplete    bool    `json:"scan_complete"`
	ScannedAt       *string `json:"scanned_at,omitempty"`
	QuarantineID    *string `json:"quarantine_id,omitempty"`
	OriginalPath    *string `json:"original_path,omitempty"`
	QuarantinedPath *string `json:"quarantined_path,omitempty"`
	Error           *string `json:"error,omitempty"`
}

// AntivirusEngineStatus summarizes the active local antivirus adapter state.
type AntivirusEngineStatus struct {
	Enabled         bool   `json:"enabled"`
	Engine          string `json:"engine"`
	EngineVersion   string `json:"engine_version"`
	DatabaseVersion string `json:"database_version"`
	Available       bool   `json:"available"`
	Workers         int    `json:"workers"`
	QuarantineDir   string `json:"quarantine_dir"`
}
