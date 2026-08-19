package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	httpapi "github.com/debankole/sbx/internal/transport/http"
)

func TestMetricsEndpointIsReachable(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "sbx_") {
		t.Errorf("body does not contain any sbx_ metric: %s", rec.Body.String())
	}
}

func TestExoticMethodDoesNotLeakIntoMetricLabels(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest("FOOBAR", "/healthz", nil))

	metricsRec := httptest.NewRecorder()
	router.ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := metricsRec.Body.String()

	if strings.Contains(body, `method="FOOBAR"`) {
		t.Errorf("metrics leaked the raw method FOOBAR as a label value:\n%s", body)
	}
	if !strings.Contains(body, `method="other"`) {
		t.Errorf("expected an exotic method to be recorded as method=\"other\", got:\n%s", body)
	}
}
