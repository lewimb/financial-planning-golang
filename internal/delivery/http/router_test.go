package delivery

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

var (
	specPathLine   = regexp.MustCompile(`^  (/\S+):\s*$`)
	specMethodLine = regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)
	specPathParam  = regexp.MustCompile(`\{(\w+)\}`)
)

// documentedRoutes reads "METHOD /path" pairs from openapi.yaml, with
// {param} rewritten to gin's :param. A line scan rather than a YAML parse:
// the file's paths section has a fixed two/four-space layout.
func documentedRoutes(t *testing.T, file string) map[string]bool {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatalf("open spec: %v", err)
	}
	defer f.Close()

	routes := map[string]bool{}
	inPaths := false
	path := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasPrefix(line, "paths:") {
			inPaths = true
			continue
		}
		if !inPaths {
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "#") {
			break // next top-level key
		}
		if m := specPathLine.FindStringSubmatch(line); m != nil {
			path = specPathParam.ReplaceAllString(m[1], ":$1")
			continue
		}
		if m := specMethodLine.FindStringSubmatch(line); m != nil && path != "" {
			routes[strings.ToUpper(m[1])+" "+path] = true
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read spec: %v", err)
	}
	return routes
}

func registeredRoutes(r *gin.Engine) map[string]bool {
	routes := map[string]bool{}
	for _, rt := range r.Routes() {
		if strings.HasPrefix(rt.Path, "/swagger") {
			continue // serves the spec; not part of it
		}
		routes[rt.Method+" "+rt.Path] = true
	}
	return routes
}

func diff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// The spec is written by hand, so nothing else stops it drifting from the
// router. Swagger UI is only as complete as this test keeps it.
func TestOpenAPISpecDocumentsEveryRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	Setup(r, Deps{})

	registered := registeredRoutes(r)
	documented := documentedRoutes(t, "../../../openapi.yaml")

	if missing := diff(registered, documented); len(missing) > 0 {
		t.Errorf("routes missing from openapi.yaml:\n  %s", strings.Join(missing, "\n  "))
	}
	if stale := diff(documented, registered); len(stale) > 0 {
		t.Errorf("openapi.yaml documents routes the router does not have:\n  %s", strings.Join(stale, "\n  "))
	}
	if len(registered) == 0 {
		t.Fatal("router registered no routes")
	}
	if !t.Failed() {
		t.Logf("%d routes, all documented", len(registered))
	}
}

func TestSwaggerServedOnlyWhenSpecGiven(t *testing.T) {
	gin.SetMode(gin.TestMode)

	on := gin.New()
	Setup(on, Deps{OpenAPISpec: []byte("openapi: 3.0.3\n")})
	for path, wantType := range map[string]string{
		"/swagger":              "text/html",
		"/swagger/openapi.yaml": "application/yaml",
	} {
		w := httptest.NewRecorder()
		on.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), wantType) {
			t.Errorf("GET %s = %d %q, want 200 %s", path, w.Code, w.Header().Get("Content-Type"), wantType)
		}
	}

	off := gin.New()
	Setup(off, Deps{})
	w := httptest.NewRecorder()
	off.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/swagger", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("docs disabled: GET /swagger = %d, want 404", w.Code)
	}
}
