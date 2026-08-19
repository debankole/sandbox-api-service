package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
)

func TestCursorRoundTrips(t *testing.T) {
	want := domain.Cursor{
		CreatedAt: time.Date(2026, 8, 18, 12, 34, 56, 123456789, time.UTC),
		ID:        uuid.MustParse("018f3a1c-0000-7000-8000-000000000001"),
	}

	got, err := domain.DecodeCursor(domain.EncodeCursor(want))
	if err != nil {
		t.Fatalf("DecodeCursor() error = %v", err)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, want.CreatedAt)
	}
	if got.ID != want.ID {
		t.Errorf("ID = %v, want %v", got.ID, want.ID)
	}
}

func TestDecodeCursorRejectsGarbage(t *testing.T) {
	for _, raw := range []string{"not-base64!!", "", "aGVsbG8=", "MjAyNi0wOC0xOA=="} {
		if _, err := domain.DecodeCursor(raw); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("DecodeCursor(%q) = %v, want ErrInvalidArgument", raw, err)
		}
	}
}

func TestNewPageAppliesDefaultAndMaximum(t *testing.T) {
	page, err := domain.NewPage("", nil)
	if err != nil {
		t.Fatalf("NewPage() error = %v", err)
	}
	if page.Limit != 50 {
		t.Errorf("default Limit = %d, want 50", page.Limit)
	}
	if page.Cursor != nil {
		t.Errorf("Cursor = %v, want nil for the first page", page.Cursor)
	}

	huge := int32(10000)
	page, err = domain.NewPage("", &huge)
	if err != nil {
		t.Fatalf("NewPage() error = %v", err)
	}
	if page.Limit != 200 {
		t.Errorf("clamped Limit = %d, want 200", page.Limit)
	}

	zero := int32(0)
	if _, err := domain.NewPage("", &zero); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("NewPage(limit=0) = %v, want ErrInvalidArgument", err)
	}
}

func TestNewPageExactMaxLimit(t *testing.T) {
	limit200 := int32(200)
	page, err := domain.NewPage("", &limit200)
	if err != nil {
		t.Fatalf("NewPage(limit=200) error = %v", err)
	}
	if page.Limit != 200 {
		t.Errorf("limit=200 -> Limit = %d, want 200", page.Limit)
	}

	limit201 := int32(201)
	page, err = domain.NewPage("", &limit201)
	if err != nil {
		t.Fatalf("NewPage(limit=201) error = %v", err)
	}
	if page.Limit != 200 {
		t.Errorf("limit=201 -> Limit = %d, want 200 (clamped)", page.Limit)
	}
}
