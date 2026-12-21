package transport

import (
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestEmbeddedDocs(t *testing.T) {
	h := newTestHandler(testConfig("http://127.0.0.1:8081/v1/chat/completions"), io.Discard)
	for _, file := range []string{"", "swagger-ui-bundle.js", "swagger-ui.css", "cluster.openapi.yaml", "manager.openapi.yaml"} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest("GET", "/docs/"+file, nil))
		if res.Code != 200 || res.Body.Len() == 0 {
			t.Fatalf("%s: %d", file, res.Code)
		}
		if strings.HasSuffix(file, ".yaml") {
			source, err := os.ReadFile("../../../../../docs/api/" + file)
			if err != nil || strings.ReplaceAll(string(source), "\r\n", "\n") != strings.ReplaceAll(res.Body.String(), "\r\n", "\n") {
				t.Fatalf("%s out of sync; rebuild monitor: %v", file, err)
			}
			if file == "cluster.openapi.yaml" {
				for _, path := range []string{"  /v1/chat/completions:", "  /monitor/status:", "  /debug:", "  /monitor/requests:"} {
					if !strings.Contains(string(source), path) {
						t.Errorf("cluster.openapi.yaml missing path %q", path)
					}
				}
			}
		}
	}
}
