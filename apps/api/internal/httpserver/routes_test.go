package httpserver

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pb33f/libopenapi"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
)

// ADR 0025, criterion 17: every operation of the contract is routed, so a new
// one cannot be forgotten. That each one has a handler is checked by the
// compiler, because handlers implements the generated interface.
func TestEveryOperationIsRouted(t *testing.T) {
	doc, err := libopenapi.NewDocument(api.Spec)
	if err != nil {
		t.Fatal(err)
	}
	model, err := doc.BuildV3Model()
	if err != nil {
		t.Fatal(err)
	}
	h := newHandler(t) // no database: a routed operation answers 500 before anything else
	n := 0
	for path, item := range model.Model.Paths.PathItems.FromOldest() {
		for method := range item.GetOperations().FromOldest() {
			n++
			url := "/v1" + strings.ReplaceAll(path, "{id}", "6b1f5a0e-3c1d-4c55-9d5e-0f6c3a2b1c0d")
			resp := serve(h, httptest.NewRequest(strings.ToUpper(method), url, nil))
			if resp.StatusCode == 404 || resp.StatusCode == 405 {
				t.Errorf("%s %s is in the contract and answers %d", strings.ToUpper(method), path, resp.StatusCode)
			}
		}
	}
	if n < 29 {
		t.Errorf("found %d operations in the contract, want at least 29", n)
	}
}
