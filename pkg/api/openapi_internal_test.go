package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// registeredServer returns a server with all routes registered and no database.
func registeredServer() *Server {
	s := &Server{mux: http.NewServeMux()}
	s.registerRoutes()
	return s
}

func TestEveryDocumentedRouteHasAnOperationDescriptor(t *testing.T) {
	t.Parallel()
	s := registeredServer()
	registered := map[string]bool{}
	ids := map[string]string{}
	var problems []string
	for _, rt := range s.routes {
		registered[rt.pattern] = true
		if !isDocumented(rt.pattern) {
			continue
		}
		doc, ok := operationDocs[rt.pattern]
		switch {
		case !ok:
			problems = append(problems, "no operation descriptor for "+rt.pattern)
		case doc.ID == "" || strings.TrimSpace(doc.Desc) == "":
			problems = append(problems, "descriptor of "+rt.pattern+" needs an ID and a Desc")
		case ids[doc.ID] != "":
			problems = append(problems, "operationId "+doc.ID+" is used by "+ids[doc.ID]+" and "+rt.pattern)
		default:
			ids[doc.ID] = rt.pattern
		}
	}
	for pattern := range operationDocs {
		if !registered[pattern] || !isDocumented(pattern) {
			problems = append(problems, "descriptor for a route that is not registered or not documented: "+pattern)
		}
	}
	sort.Strings(problems)
	for _, problem := range problems {
		t.Error(problem)
	}
}

func TestOpenAPISpecIsConsistent(t *testing.T) {
	t.Parallel()
	s := registeredServer()
	var spec struct {
		OpenAPI    string                    `json:"openapi"`
		Paths      map[string]map[string]any `json:"paths"`
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(s.openAPI, &spec); err != nil {
		t.Fatalf("the description is not valid JSON: %v", err)
	}
	if !strings.HasPrefix(spec.OpenAPI, "3.1") {
		t.Fatalf("openapi version %q, want 3.1.x", spec.OpenAPI)
	}
	if len(spec.Paths) == 0 {
		t.Fatal("no paths")
	}
	for name, schema := range spec.Components.Schemas {
		if schema == nil {
			t.Errorf("schema %s was reserved but never built", name)
		}
	}
	// Every reference must point at a schema that exists.
	for _, ref := range collectRefs(spec.Paths, spec.Components.Schemas) {
		name, isSchema := strings.CutPrefix(ref, "#/components/schemas/")
		if _, known := spec.Components.Schemas[name]; isSchema && !known {
			t.Errorf("dangling reference %s", ref)
		}
	}
	for _, rt := range s.routes {
		if isDocumented(rt.pattern) {
			method, path, _ := strings.Cut(rt.pattern, " ")
			if spec.Paths[path][strings.ToLower(method)] == nil {
				t.Errorf("%s is not in the description", rt.pattern)
			}
		}
	}
}

func collectRefs(nodes ...any) []string {
	var refs []string
	var walk func(any)
	walk = func(node any) {
		switch node := node.(type) {
		case map[string]any:
			if ref, ok := node["$ref"].(string); ok {
				refs = append(refs, ref)
			}
			for _, child := range node {
				walk(child)
			}
		case map[string]map[string]any:
			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	for _, node := range nodes {
		walk(node)
	}
	return refs
}

func TestSchemasComeFromTheGoTypes(t *testing.T) {
	t.Parallel()
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]map[string]any `json:"properties"`
				Required   []string                  `json:"required"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(registeredServer().openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	card := spec.Components.Schemas["CardDetail"]
	// Embedded structs are flattened, pointers are nullable, omitempty is optional, tags refine.
	if card.Properties["title"] == nil || card.Properties["comments"] == nil {
		t.Fatalf("CardDetail properties: %v", card.Properties)
	}
	if types, _ := card.Properties["due_at"]["type"].([]any); len(types) != 2 {
		t.Errorf("due_at should be a nullable string: %v", card.Properties["due_at"])
	}
	if enum, _ := spec.Components.Schemas["Board"].Properties["visibility"]["enum"].([]any); len(enum) != 3 {
		t.Errorf("visibility enum: %v", spec.Components.Schemas["Board"].Properties["visibility"])
	}
	member := spec.Components.Schemas["BoardMember"]
	for _, name := range member.Required {
		if name == "email" {
			t.Error("email is omitempty and must not be required")
		}
	}
}

func TestOpenAPIIsServedWithoutLogin(t *testing.T) {
	t.Parallel()
	s := registeredServer()
	response := httptest.NewRecorder()
	s.mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, content type %q", response.Code, response.Header().Get("Content-Type"))
	}
	if response.Body.String() != string(s.openAPI) {
		t.Fatal("served body differs from the generated description")
	}
}
