package types

// Index refers to the submitted targets array. A target string can occur more than once.
type AssetImportRow struct {
	Index         int    `json:"index"`
	Status        string `json:"status"` // created, skipped, failed, pending, repaired
	Message       string `json:"message,omitempty"`
	TargetArchive string `json:"targetArchive,omitempty"` // archived or unknown, independent of the write result
}
