package portal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadBoundedJSON(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		want int
	}{
		{"valid", `{"name":"foo"}`, http.StatusOK},
		{"oversized", `{"name":"` + strings.Repeat("a", 64) + `"}`, http.StatusRequestEntityTooLarge},
		{"invalid UTF-8", "{\"name\":\"\xff\"}", http.StatusBadRequest},
		{"trailing data", `{"name":"foo"}{}`, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(test.body))
			response := httptest.NewRecorder()
			handler := http.MaxBytesHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var input struct {
					Name string `json:"name"`
				}
				if readJSON(w, r, &input) && input.Name != "foo" {
					t.Fatalf("unexpected name %q", input.Name)
				}
			}), 32)
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d", response.Code, test.want)
			}
		})
	}
}
