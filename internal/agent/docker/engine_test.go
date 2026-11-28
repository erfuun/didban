package docker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInspectRequestCarriesAPIVersion(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Write([]byte(`{"Id":"abc","Name":"/x"}`))
	}))
	defer srv.Close()
	e := &engine{
		raw:        srv.Client(),
		base:       srv.URL,
		apiVersion: func(context.Context) (string, error) { return "1.47", nil },
	}
	if _, err := e.inspectContainer(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1.47/containers/abc/json" {
		t.Fatalf("path = %q", gotPath)
	}
}
