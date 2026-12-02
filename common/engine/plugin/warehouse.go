package plugin

import "strings"

type WarehouseBinding struct {
	StorageEngineID uint   `json:"storage_engine_id"`
	Bucket          string `json:"bucket"`
	Prefix          string `json:"prefix"`
}

// Contains tests the dedicated prefix against a complete bucket-relative key.
func (b WarehouseBinding) Contains(engineID uint, bucket, key string) bool {
	return engineID == b.StorageEngineID && b.Bucket == bucket && (key == b.Prefix || b.Prefix == "" || strings.HasPrefix(key, b.Prefix+"/"))
}
func (b WarehouseBinding) Overlaps(other WarehouseBinding) bool {
	return b.Contains(other.StorageEngineID, other.Bucket, other.Prefix) || other.Contains(b.StorageEngineID, b.Bucket, b.Prefix)
}
