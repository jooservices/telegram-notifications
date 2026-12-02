package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func serve(t *testing.T, files fstest.MapFS, path string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handlerFor(files).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestServesAssetsAndFallsBackToIndexForClientRoutes(t *testing.T) {
	files := fstest.MapFS{"index.html": {Data: []byte("<html>console</html>")}, "assets/app.js": {Data: []byte("console.log(1)")}}
	if r := serve(t, files, "/assets/app.js"); r.Code != 200 || r.Body.String() != "console.log(1)" || !strings.Contains(r.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %q %v", r.Code, r.Body.String(), r.Header())
	}
	for _, path := range []string{"/", "/producers", "/limits/deep/route", "/assets"} {
		if r := serve(t, files, path); r.Code != 200 || r.Body.String() != "<html>console</html>" || r.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(r.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("%s: %d %q %v", path, r.Code, r.Body.String(), r.Header())
		}
	}
}

func TestNeverAnswersApiOrHealthPathsWithAPage(t *testing.T) {
	files := fstest.MapFS{"index.html": {Data: []byte("<html>console</html>")}}
	for _, path := range []string{"/v1/unknown", "/v1/operator/nothing", "/health/unknown"} {
		if r := serve(t, files, path); r.Code != http.StatusNotFound || strings.Contains(r.Body.String(), "console") {
			t.Fatalf("%s: %d %q", path, r.Code, r.Body.String())
		}
	}
}

func TestExplainsAnUnbuiltConsole(t *testing.T) {
	if r := serve(t, fstest.MapFS{}, "/"); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "make build") {
		t.Fatalf("unbuilt console: %d %q", r.Code, r.Body.String())
	}
}

func TestEmbeddedHandlerIsAvailable(t *testing.T) {
	recorder := httptest.NewRecorder()
	Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/x", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("embedded handler: %d", recorder.Code)
	}
}
