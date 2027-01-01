package types

import "cscan/internal/model"

type InventoryRegistration = model.InventoryRegistration

type InventorySnapshot struct {
	State     string `json:"state"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

type InventoryCleanupResult struct {
	State string `json:"state"`
	Count int64  `json:"count"`
}
