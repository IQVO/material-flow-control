package http_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	mfchttp "github.com/IQVO/material-flow-control/internal/adapters/inbound/http"
)

// The routes the router serves are the operations apis/openapi.yaml publishes, method for method, so a route can
// neither ship undocumented nor be documented without a handler.
func TestTheRouterServesExactlyTheOperationsOfTheOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../../../apis/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `yaml:"operationId"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var want []string
	for path, ops := range spec.Paths {
		for method, op := range ops {
			if op.OperationID == "" {
				t.Fatalf("%s %s has no operationId", method, path)
			}
			want = append(want, strings.ToUpper(method)+" "+path)
		}
	}
	got := mfchttp.Routes(newAPI(t).h)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("routes = %v\nopenapi = %v", got, want)
	}
}
