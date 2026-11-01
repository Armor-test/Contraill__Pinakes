package api

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestEveryRouteIsInOpenAPISpec(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	for pattern := range (&Server{}).Routes() {
		method, path, _ := strings.Cut(pattern, " ")
		op, ok := spec.Paths[path][strings.ToLower(method)].(map[string]any)
		if !ok {
			t.Errorf("route %q missing from openapi.yaml", pattern)
			continue
		}
		if _, planned := op["x-milestone"]; planned {
			t.Errorf("route %q is implemented; remove x-milestone from openapi.yaml", pattern)
		}
	}
}
