package domain_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/debankole/sbx/internal/domain"
)

func TestValidateMetadataAcceptsSmallObjects(t *testing.T) {
	for _, raw := range []string{`{}`, `{"run_id":"abc","user":"42"}`, `{"n":1,"ok":true}`} {
		if err := domain.ValidateMetadata([]byte(raw)); err != nil {
			t.Errorf("ValidateMetadata(%s) = %v, want nil", raw, err)
		}
	}
}

func TestValidateMetadataRejectsNonObjects(t *testing.T) {
	for _, raw := range []string{`[]`, `"str"`, `5`, `null`, `{`} {
		err := domain.ValidateMetadata([]byte(raw))
		if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("ValidateMetadata(%s) = %v, want ErrInvalidArgument", raw, err)
		}
	}
}

func TestValidateMetadataRejectsOversizePayload(t *testing.T) {
	big := map[string]string{"k": strings.Repeat("x", 5000)}
	raw, err := json.Marshal(big)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(raw); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("ValidateMetadata(5KB) = %v, want ErrInvalidArgument", err)
	}
}

func TestValidateMetadataRejectsTooManyKeys(t *testing.T) {
	m := map[string]string{}
	for i := range 40 {
		m[fmt.Sprintf("k%d", i)] = "v"
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(raw); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("ValidateMetadata(40 keys) = %v, want ErrInvalidArgument", err)
	}
}

func TestValidateMetadataRejectsLongKeyAndLongValue(t *testing.T) {
	longKey, err := json.Marshal(map[string]string{strings.Repeat("k", 100): "v"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(longKey); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("long key = %v, want ErrInvalidArgument", err)
	}

	longVal, err := json.Marshal(map[string]string{"k": strings.Repeat("v", 2000)})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(longVal); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("long value = %v, want ErrInvalidArgument", err)
	}
}

func TestValidateMetadataExactBoundaryKeys(t *testing.T) {
	// At boundary: 32 keys should pass
	m32 := map[string]string{}
	for i := range 32 {
		m32[fmt.Sprintf("k%d", i)] = "v"
	}
	raw32, err := json.Marshal(m32)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(raw32); err != nil {
		t.Errorf("ValidateMetadata(32 keys) = %v, want nil", err)
	}

	// Over boundary: 33 keys should fail
	m33 := map[string]string{}
	for i := range 33 {
		m33[fmt.Sprintf("k%d", i)] = "v"
	}
	raw33, err := json.Marshal(m33)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(raw33); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("ValidateMetadata(33 keys) = %v, want ErrInvalidArgument", err)
	}
}

func TestValidateMetadataExactBoundaryKeyLength(t *testing.T) {
	// At boundary: 64-byte key should pass
	key64 := strings.Repeat("k", 64)
	raw64, err := json.Marshal(map[string]string{key64: "v"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(raw64); err != nil {
		t.Errorf("ValidateMetadata(64-byte key) = %v, want nil", err)
	}

	// Over boundary: 65-byte key should fail
	key65 := strings.Repeat("k", 65)
	raw65, err := json.Marshal(map[string]string{key65: "v"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(raw65); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("ValidateMetadata(65-byte key) = %v, want ErrInvalidArgument", err)
	}
}

func TestValidateMetadataExactBoundaryValueLength(t *testing.T) {
	// At boundary: 1024-byte string value should pass
	val1024 := strings.Repeat("v", 1024)
	raw1024, err := json.Marshal(map[string]string{"k": val1024})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(raw1024); err != nil {
		t.Errorf("ValidateMetadata(1024-byte value) = %v, want nil", err)
	}

	// Over boundary: 1025-byte string value should fail
	val1025 := strings.Repeat("v", 1025)
	raw1025, err := json.Marshal(map[string]string{"k": val1025})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := domain.ValidateMetadata(raw1025); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("ValidateMetadata(1025-byte value) = %v, want ErrInvalidArgument", err)
	}
}
