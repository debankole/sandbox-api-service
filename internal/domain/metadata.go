package domain

import (
	"encoding/json"
	"fmt"
)

// Bounds on client-supplied sandbox metadata.
const (
	MetadataMaxBytes    = 4096
	MetadataMaxKeys     = 32
	MetadataMaxKeyLen   = 64
	MetadataMaxValueLen = 1024
)

// ValidateMetadata checks that raw is a JSON object within the documented
// bounds. An empty input is treated as an empty object.
func ValidateMetadata(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	if len(raw) > MetadataMaxBytes {
		return fmt.Errorf("%w: metadata must be at most %d bytes, got %d",
			ErrInvalidArgument, MetadataMaxBytes, len(raw))
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("%w: metadata must be a JSON object", ErrInvalidArgument)
	}
	if fields == nil {
		return fmt.Errorf("%w: metadata must be a JSON object", ErrInvalidArgument)
	}
	if len(fields) > MetadataMaxKeys {
		return fmt.Errorf("%w: metadata must have at most %d keys, got %d",
			ErrInvalidArgument, MetadataMaxKeys, len(fields))
	}

	for key, value := range fields {
		if len(key) > MetadataMaxKeyLen {
			return fmt.Errorf("%w: metadata key %q exceeds %d bytes",
				ErrInvalidArgument, key, MetadataMaxKeyLen)
		}
		var s string
		if err := json.Unmarshal(value, &s); err == nil && len(s) > MetadataMaxValueLen {
			return fmt.Errorf("%w: metadata value for %q exceeds %d bytes",
				ErrInvalidArgument, key, MetadataMaxValueLen)
		}
	}
	return nil
}
