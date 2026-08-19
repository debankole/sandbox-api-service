package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
)

func TestSandboxMetadataNumbersSurviveTheWire(t *testing.T) {
	for _, stored := range []string{
		`{"id":9007199254740993}`,
		`{"n":1e400}`,
		`{"f":1.50}`,
	} {
		if err := domain.ValidateMetadata([]byte(stored)); err != nil {
			t.Fatalf("ValidateMetadata(%s) rejected it, so this input can never be stored: %v", stored, err)
		}
		resp, err := toSandboxResponse(domain.Sandbox{ID: uuid.New(), Metadata: json.RawMessage(stored)})
		if err != nil {
			t.Fatalf("toSandboxResponse(%s): %v", stored, err)
		}
		got, err := json.Marshal(resp.Metadata)
		if err != nil {
			t.Fatalf("marshal %s: %v", stored, err)
		}
		if string(got) != stored {
			t.Errorf("metadata changed on the wire: stored %s, served %s", stored, got)
		}
	}
}

func TestSandboxMetadataEmptySerialisesAsObject(t *testing.T) {
	for _, stored := range []json.RawMessage{nil, json.RawMessage(``), json.RawMessage(`{}`)} {
		resp, err := toSandboxResponse(domain.Sandbox{ID: uuid.New(), Metadata: stored})
		if err != nil {
			t.Fatalf("toSandboxResponse(%q): %v", stored, err)
		}
		got, err := json.Marshal(resp.Metadata)
		if err != nil {
			t.Fatalf("marshal %q: %v", stored, err)
		}
		if string(got) != `{}` {
			t.Errorf("empty metadata %q served as %s, want {}", stored, got)
		}
	}
}
