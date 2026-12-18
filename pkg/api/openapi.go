package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The OpenAPI description at /api/openapi.json is generated at start-up from two things: the
// routes that are registered (so a route cannot be forgotten silently, see openapi_test.go) and
// the operation descriptors in openapi_operations.go, which name the Go types of each request
// and response. Schemas come from those types by reflection, so they cannot drift from the
// handlers. Struct tags refine them: `json` as usual (omitempty makes a field optional, a
// pointer makes it nullable), `enum:"a,b"` lists the values of a string, `doc:"..."` describes a
// field.
//
// The instance admin routes under /api/admin/ are left out on purpose: tokens cannot use them,
// and the API is described for scripts and agents.

// route is a registered endpoint.
type route struct {
	pattern string
	// open routes also serve logged-out visitors.
	open bool
}

// operationDoc describes one endpoint for OpenAPI. Only what the route cannot tell is here.
type operationDoc struct {
	// ID is the operationId, unique and in camelCase.
	ID string
	// Desc says what the endpoint does and when to use it, for people and LLM agents. Its first
	// sentence is the summary.
	Desc  string
	Query []queryParam
	// Body is a value of the request body's Go type (nil for none); Required names the fields
	// that must be present.
	Body     any
	Required []string
	// Upload says the body is multipart/form-data with a "file" part instead of JSON.
	Upload bool
	// Response is a value of the response body's Go type; nil means 204 No Content.
	Response any
	// Status is the success status, 200 unless set.
	Status int
	// RawContentType is set when the response is not JSON, such as a file or an event stream.
	RawContentType string
}

type queryParam struct {
	Name, Type, Desc string
}

const adminPrefix = "/api/admin/"

// browserPrefix holds the routes only a browser follows (the redirects of single sign-on).
const browserPrefix = "/api/auth/oidc/"

// pushPrefix holds the routes of the push subscriptions, which only the page and its service worker call.
const pushPrefix = "/api/me/push"

// emailPrefix holds the routes that confirm the address, which only the page calls.
const emailPrefix = "/api/me/email"

// notificationMailPrefix is the old path of the address confirmation, kept as an alias for one release.
const notificationMailPrefix = "/api/me/notification-mail"

// mailLinkPrefix holds the routes behind the links in mails (unsubscribe), which mail clients and the page call.
const mailLinkPrefix = "/api/notification-mail/"

// isDocumented is false for the routes openapi.json leaves out.
func isDocumented(pattern string) bool {
	return !strings.Contains(pattern, " "+adminPrefix) && !strings.Contains(pattern, " "+browserPrefix) && !strings.Contains(pattern, " "+pushPrefix) && !strings.Contains(pattern, " "+emailPrefix) && !strings.Contains(pattern, " "+notificationMailPrefix) && !strings.Contains(pattern, " "+mailLinkPrefix)
}

// schemaBuilder turns Go types into JSON schemas; named structs become components.
type schemaBuilder struct {
	components map[string]any
}

var timeType = reflect.TypeFor[time.Time]()

func (b *schemaBuilder) schemaOf(t reflect.Type) map[string]any {
	if t == timeType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return nullable(b.schemaOf(t.Elem()))
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 { // encoding/json writes []byte as base64
			return map[string]any{"type": "string", "format": "byte"}
		}
		return map[string]any{"type": "array", "items": b.schemaOf(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": b.schemaOf(t.Elem())}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		return b.structSchema(t)
	}
	panic("openapi: no schema for " + t.String())
}

// nullable allows null next to what the schema allows.
func nullable(schema map[string]any) map[string]any {
	if kind, ok := schema["type"].(string); ok {
		out := withKey(schema, "type", nil)
		out["type"] = []string{kind, "null"}
		return out
	}
	return map[string]any{"oneOf": []any{schema, map[string]any{"type": "null"}}}
}

func (b *schemaBuilder) structSchema(t reflect.Type) map[string]any {
	// optional[T] is a PATCH field that tells absent from null; on the wire it is T or null.
	if strings.HasPrefix(t.Name(), "optional[") {
		value, _ := t.FieldByName("Value")
		return b.schemaOf(value.Type)
	}
	name := componentName(t)
	if name != "" {
		if _, known := b.components[name]; known {
			return map[string]any{"$ref": "#/components/schemas/" + name}
		}
		b.components[name] = nil // reserved, so that recursive types terminate
	}
	properties := map[string]any{}
	var required []string
	b.collectFields(t, properties, &required)
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	if name == "" {
		return schema
	}
	b.components[name] = schema
	return map[string]any{"$ref": "#/components/schemas/" + name}
}

// collectFields adds the JSON fields of the struct, those of embedded structs included.
func (b *schemaBuilder) collectFields(t reflect.Type, properties map[string]any, required *[]string) {
	for i := range t.NumField() {
		field := t.Field(i)
		tag := field.Tag.Get("json")
		if tag == "-" {
			continue
		}
		jsonName, options, _ := strings.Cut(tag, ",")
		if field.Anonymous && jsonName == "" {
			b.collectFields(field.Type, properties, required)
			continue
		}
		if !field.IsExported() {
			continue
		}
		if jsonName == "" {
			jsonName = field.Name
		}
		schema := b.schemaOf(field.Type)
		if values := field.Tag.Get("enum"); values != "" {
			schema = withEnum(schema, strings.Split(values, ","))
		}
		if doc := field.Tag.Get("doc"); doc != "" {
			schema = withDescription(schema, doc)
		}
		properties[jsonName] = schema
		isOptional := strings.Contains(options, "omitempty") || field.Type.Kind() == reflect.Pointer ||
			strings.HasPrefix(field.Type.Name(), "optional[")
		// A field of the outer struct replaces the embedded one of the same name (cardDetail.Reactions).
		if !isOptional && !slices.Contains(*required, jsonName) {
			*required = append(*required, jsonName)
		}
	}
}

// withDescription adds a description; next to a $ref it goes on a wrapper, since not every
// tool reads siblings of a reference.
func withDescription(schema map[string]any, description string) map[string]any {
	if _, isRef := schema["$ref"]; isRef {
		return map[string]any{"allOf": []any{schema}, "description": description}
	}
	return withKey(schema, "description", description)
}

func withEnum(schema map[string]any, values []string) map[string]any {
	return withKey(schema, "enum", values)
}

func withKey(schema map[string]any, key string, value any) map[string]any {
	out := map[string]any{key: value}
	for k, v := range schema {
		out[k] = v
	}
	return out
}

// componentName is the schema name of a named struct, "" for an anonymous one.
func componentName(t reflect.Type) string {
	name := t.Name()
	if name == "" {
		return ""
	}
	runes := []rune(name)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// buildOpenAPI describes the routes with their operation descriptors. A documented route
// without a descriptor is left out; openapi_test.go makes that a failure.
func buildOpenAPI(routes []route, docs map[string]operationDoc) ([]byte, error) {
	b := &schemaBuilder{components: map[string]any{"Error": map[string]any{
		"type": "object", "properties": map[string]any{"error": map[string]any{"type": "string"}, "code": map[string]any{"type": "string"}},
		"required": []string{"error"},
	}}}
	paths := map[string]map[string]any{}
	for _, rt := range routes {
		doc, described := docs[rt.pattern]
		if !isDocumented(rt.pattern) || !described {
			continue
		}
		method, path, _ := strings.Cut(rt.pattern, " ")
		if paths[path] == nil {
			paths[path] = map[string]any{}
		}
		paths[path][strings.ToLower(method)] = b.operation(rt, method, path, doc)
	}
	spec := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title": "Lanes API", "version": "1", "description": apiDescription,
		},
		"servers": []any{map[string]any{"url": "/"}},
		"paths":   paths,
		"components": map[string]any{
			"securitySchemes": securitySchemes,
			"responses": map[string]any{"Error": map[string]any{
				"description": errorDescription,
				"content": map[string]any{"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/Error"},
				}},
			}},
			"schemas": b.components,
		},
	}
	return json.MarshalIndent(spec, "", "  ")
}

func (b *schemaBuilder) operation(rt route, method, path string, doc operationDoc) map[string]any {
	summary, _, _ := strings.Cut(doc.Desc, ". ")
	op := map[string]any{
		"operationId": doc.ID,
		"summary":     strings.TrimSuffix(summary, "."),
		"description": doc.Desc,
	}
	var parameters []any
	for _, part := range strings.Split(path, "/") {
		if name, isWildcard := strings.CutPrefix(part, "{"); isWildcard {
			parameters = append(parameters, map[string]any{
				"name": strings.TrimSuffix(name, "}"), "in": "path", "required": true,
				"schema": map[string]any{"type": "string"},
			})
		}
	}
	for _, q := range doc.Query {
		parameters = append(parameters, map[string]any{
			"name": q.Name, "in": "query", "description": q.Desc, "schema": map[string]any{"type": q.Type},
		})
	}
	if parameters != nil {
		op["parameters"] = parameters
	}
	switch {
	case doc.Upload:
		op["requestBody"] = map[string]any{"required": true, "content": map[string]any{"multipart/form-data": map[string]any{
			"schema": map[string]any{
				"type": "object", "required": []string{"file"},
				"properties": map[string]any{"file": map[string]any{"type": "string", "format": "binary"}},
			},
		}}}
	case doc.Body != nil:
		schema := b.schemaOf(reflect.TypeOf(doc.Body))
		op["requestBody"] = map[string]any{"required": true, "content": map[string]any{
			"application/json": map[string]any{"schema": withRequired(schema, doc.Required)},
		}}
	}

	status := doc.Status
	if status == 0 {
		status = http.StatusOK
	}
	responses := map[string]any{"default": map[string]any{"$ref": "#/components/responses/Error"}}
	switch {
	case doc.RawContentType != "":
		responses[strconv.Itoa(status)] = map[string]any{"description": "OK", "content": map[string]any{doc.RawContentType: map[string]any{}}}
	case doc.Response == nil:
		responses["204"] = map[string]any{"description": "No content"}
	default:
		responses[strconv.Itoa(status)] = map[string]any{"description": http.StatusText(status), "content": map[string]any{
			"application/json": map[string]any{"schema": b.schemaOf(reflect.TypeOf(doc.Response))},
		}}
	}
	op["responses"] = responses

	session := map[string]any{"cookieAuth": []any{}}
	if method != http.MethodGet && method != http.MethodHead {
		session["csrfHeader"] = []any{}
	}
	security := []any{session}
	if !isSessionOnly(rt.pattern) {
		security = append(security, map[string]any{"bearerAuth": []any{}})
	}
	if rt.open {
		security = append([]any{map[string]any{}}, security...)
	}
	op["security"] = security
	return op
}

// withRequired lists the required fields of a body schema; next to a $ref it goes on a wrapper.
func withRequired(schema map[string]any, required []string) map[string]any {
	if len(required) == 0 {
		return schema
	}
	if _, isRef := schema["$ref"]; isRef {
		return map[string]any{"allOf": []any{schema}, "required": required}
	}
	return withKey(schema, "required", required)
}

const (
	apiDescription = "The JSON API of Lanes. Errors are `{\"error\": \"message\"}`; timestamps are RFC 3339.\n\n" +
		"Authenticate with an API token (`Authorization: Bearer lanes_...`, created in the profile dialog) " +
		"or, like the web app, with the session cookie plus the header `X-Requested-With: lanes` on every " +
		"mutation. A request with an Authorization header is authenticated by the token alone, needs no CSRF " +
		"header, and is limited to 600 requests per minute (429 with `Retry-After`).\n\n" +
		"A token has the rights of its user on boards and teams, but no instance admin rights. Not available " +
		"with a token: token management, `PATCH /api/me`, logout and the instance admin routes under " +
		"`/api/admin/` (not described here)."
	errorDescription = "Error: 400 invalid input, 401 not logged in or bad token, 403 not allowed (or the CSRF " +
		"header is missing for a session), 404 not found or no access, 409 conflict, 429 rate limited."
)

var securitySchemes = map[string]any{
	"bearerAuth": map[string]any{"type": "http", "scheme": "bearer", "description": "An API token, `lanes_...`."},
	"cookieAuth": map[string]any{
		"type": "apiKey", "in": "cookie", "name": sessionCookie,
		"description": "Set by login or register. Mutations also need `csrfHeader`.",
	},
	"csrfHeader": map[string]any{
		"type": "apiKey", "in": "header", "name": csrfHeader,
		"description": "Must be `" + csrfValue + "` on every mutation made with the session cookie.",
	},
}

func (s *Server) serveOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(s.openAPI)
}
