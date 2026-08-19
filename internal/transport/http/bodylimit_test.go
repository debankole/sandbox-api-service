package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	httpapi "github.com/debankole/sbx/internal/transport/http"
)

// rootBodyLimit mirrors the unexported maxRequestBodyBytes the router mounts.
const rootBodyLimit = 1 << 20

// countingBody is an oversize but schema-valid JSON body that records how many
// bytes anything downstream actually consumed.
type countingBody struct {
	remaining io.Reader
	read      atomic.Int64
}

func newCountingBody(field string, size int) *countingBody {
	prefix := `{"` + field + `":"`
	suffix := `"}`
	return &countingBody{remaining: io.MultiReader(
		strings.NewReader(prefix),
		io.LimitReader(filler{}, int64(size)),
		strings.NewReader(suffix),
	)}
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.remaining.Read(p)
	c.read.Add(int64(n))
	return n, err
}

// filler is an endless stream of a JSON-safe byte.
type filler struct{}

func (filler) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	return len(p), nil
}

func TestOversizeBodyOnAuthRouteIsRejectedInTheEnvelope(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{}))

	body := newCountingBody("refresh_token", 8<<20)
	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
	assertErrorEnvelope(t, rec, "invalid_request")
	assertBounded(t, body)
}

func TestOversizeBodyOnV1RouteIsRejectedBeforeAuthentication(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{}))

	body := newCountingBody("name", 8<<20)
	req := httptest.NewRequest(http.MethodPost, "/v1/projects", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
	assertErrorEnvelope(t, rec, "invalid_request")
	assertBounded(t, body)
}

func assertErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder, wantCode string) {
	t.Helper()

	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if body.Code != wantCode {
		t.Errorf("code = %q, want %q", body.Code, wantCode)
	}
	if body.RequestID == "" {
		t.Error("request_id is empty: the response is not correlatable with the log line")
	}
}

func assertBounded(t *testing.T, body *countingBody) {
	t.Helper()

	if got := body.read.Load(); got > rootBodyLimit+1024 {
		t.Errorf("read %d bytes of the request body, want no more than ~%d: "+
			"the body was buffered in full before anything rejected it", got, rootBodyLimit)
	}
}
