package domain

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Cursor is a keyset pagination position.
type Cursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// Page bounds a list query. A nil Cursor means the first page.
type Page struct {
	Cursor *Cursor
	Limit  int32
}

const (
	DefaultPageLimit = 50
	MaxPageLimit     = 200
)

// EncodeCursor renders a cursor as an opaque token.
func EncodeCursor(c Cursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func DecodeCursor(token string) (Cursor, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return Cursor{}, fmt.Errorf("%w: malformed cursor", ErrInvalidArgument)
	}
	createdAt, id, found := strings.Cut(string(decoded), "|")
	if !found {
		return Cursor{}, fmt.Errorf("%w: malformed cursor", ErrInvalidArgument)
	}
	ts, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return Cursor{}, fmt.Errorf("%w: malformed cursor timestamp", ErrInvalidArgument)
	}
	parsedID, err := uuid.Parse(id)
	if err != nil {
		return Cursor{}, fmt.Errorf("%w: malformed cursor id", ErrInvalidArgument)
	}
	return Cursor{CreatedAt: ts, ID: parsedID}, nil
}

// NewPage builds a Page from raw query parameters.
func NewPage(rawCursor string, rawLimit *int32) (Page, error) {
	page := Page{Limit: DefaultPageLimit}

	if rawLimit != nil {
		if *rawLimit <= 0 {
			return Page{}, fmt.Errorf("%w: limit must be positive", ErrInvalidArgument)
		}
		page.Limit = min(*rawLimit, MaxPageLimit)
	}
	if rawCursor != "" {
		cursor, err := DecodeCursor(rawCursor)
		if err != nil {
			return Page{}, err
		}
		page.Cursor = &cursor
	}
	return page, nil
}
