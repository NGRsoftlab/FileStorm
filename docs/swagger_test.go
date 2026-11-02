package docs_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"file-generator/docs"
	httpSwagger "github.com/swaggo/http-swagger"
)

type operation struct {
	Security  []map[string][]string      `json:"security"`
	Responses map[string]json.RawMessage `json:"responses"`
}

type specification struct {
	Host                string                                     `json:"host"`
	Schemes             []string                                   `json:"schemes"`
	BasePath            string                                     `json:"basePath"`
	Paths               map[string]map[string]operation            `json:"paths"`
	SecurityDefinitions map[string]struct{ Type, Name, In string } `json:"securityDefinitions"`
}

func literal(expr ast.Expr) string {
	if value, ok := expr.(*ast.BasicLit); ok && value.Kind == token.STRING {
		text, _ := strconv.Unquote(value.Value)
		return text
	}
	return ""
}

func parseFile(t *testing.T, path string) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// Derive expected operations from routing code, not from the annotations.
func routeOperations(t *testing.T) map[string]bool {
	t.Helper()
	want := map[string]bool{}
	ast.Inspect(parseFile(t, "../cmd/generator/main.go"), func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || method.Sel.Name != "Methods" {
			return true
		}
		route, ok := method.X.(*ast.CallExpr)
		if !ok || len(route.Args) == 0 {
			return true
		}
		path := literal(route.Args[0])
		if !strings.HasPrefix(path, "/api/v1/") {
			return true
		}
		for _, arg := range call.Args {
			want[strings.ToLower(literal(arg))+" "+path] = true
		}
		return true
	})
	ast.Inspect(parseFile(t, "../internal/validation/http.go"), func(node ast.Node) bool {
		both, ok := node.(*ast.BinaryExpr)
		if !ok || both.Op != token.LAND {
			return true
		}
		left, ok := both.X.(*ast.BinaryExpr)
		if !ok || left.Op != token.EQL {
			return true
		}
		id, ok := left.X.(*ast.Ident)
		if !ok || id.Name != "endpoint" {
			return true
		}
		right, ok := both.Y.(*ast.BinaryExpr)
		if !ok || right.Op != token.EQL {
			return true
		}
		field, ok := right.X.(*ast.SelectorExpr)
		if !ok || field.Sel.Name != "Method" {
			return true
		}
		want[strings.ToLower(literal(right.Y))+" /api/v1/validation/"+literal(left.Y)] = true
		return true
	})
	if len(want) < 20 {
		t.Fatal("route extraction unexpectedly incomplete", want)
	}
	return want
}

func TestSwaggerRoutesAndAuthentication(t *testing.T) {
	var spec specification
	if err := json.Unmarshal([]byte(docs.SwaggerInfo.ReadDoc()), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Host != "" || len(spec.Schemes) != 0 || spec.BasePath != "/api/v1" {
		t.Fatal("Swagger must use the current origin and a single /api/v1 prefix")
	}
	want := routeOperations(t)
	got := map[string]bool{}
	for path, methods := range spec.Paths {
		if strings.HasPrefix(path, "/api/v1") {
			t.Fatal("duplicated API prefix", path)
		}
		for method, op := range methods {
			got[method+" "+spec.BasePath+path] = true
			protected := strings.HasPrefix(path, "/validation/") && !(path == "/validation/session" && method == "post")
			if protected {
				if len(op.Security) != 1 {
					t.Fatalf("missing auth: %s %s", method, path)
				}
				if _, ok := op.Security[0]["ValidationBearer"]; !ok {
					t.Fatal("wrong auth scheme", path)
				}
			} else if len(op.Security) != 0 {
				t.Fatal("unexpected auth", path)
			}
			if strings.HasPrefix(path, "/validation/") {
				for _, code := range []string{"401", "503"} {
					if _, ok := op.Responses[code]; !ok {
						t.Fatal("missing auth/disabled response", path, code)
					}
				}
			}
		}
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("route mismatch\nactual: %v\ndocumented: %v", want, got)
	}
	auth := spec.SecurityDefinitions["ValidationBearer"]
	if auth.Type != "apiKey" || auth.In != "header" || auth.Name != "Authorization" {
		t.Fatal("invalid bearer scheme", auth)
	}
}

func TestServedSwaggerMatchesGeneratedJSON(t *testing.T) {
	request := httptest.NewRequest("GET", "http://10.130.8.21:8080/swagger/doc.json", nil)
	w := httptest.NewRecorder()
	httpSwagger.WrapHandler(w, request)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	file, err := os.ReadFile("swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	var served, generated map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &served); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(file, &generated); err != nil {
		t.Fatal(err)
	}
	// swag's runtime template includes empty origin fields omitted in the JSON file.
	if served["host"] != "" {
		t.Fatal("runtime spec is pinned to a host")
	}
	delete(served, "host")
	if schemes, ok := served["schemes"].([]any); ok && len(schemes) != 0 {
		t.Fatal("runtime spec is pinned to a scheme")
	}
	delete(served, "schemes")
	if !reflect.DeepEqual(served, generated) {
		t.Fatal("served Swagger differs from generated swagger.json; regenerate docs")
	}
	page := httptest.NewRecorder()
	httpSwagger.WrapHandler(page, httptest.NewRequest("GET", "/swagger/index.html", nil))
	if page.Code != 200 || !strings.Contains(page.Body.String(), "doc.json") {
		t.Fatal("Swagger UI is unavailable or has no local spec URL")
	}
}
