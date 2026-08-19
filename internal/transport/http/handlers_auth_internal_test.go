package httpapi

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandleAuthRefreshRejectsEmptyTokenDirectly(t *testing.T) {
	s := &Server{deps: Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/auth/refresh", strings.NewReader(`{"refresh_token":""}`))
	req.Header.Set("Content-Type", "application/json")

	s.handleAuthRefresh(rec, req)

	if rec.Code != 400 {
		t.Fatalf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "refresh_token is required") {
		t.Errorf("body = %s, want it to mention refresh_token is required", rec.Body.String())
	}
}
