package probe

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheck(t *testing.T) {
	tests := []struct {
		name       string
		code       int    // status the fake server sends back
		wantStatus Status // what we expect Check to say
	}{
		{name: "200 is up", code: http.StatusOK, wantStatus: StatusUp},
		{name: "500 is down", code: http.StatusInternalServerError, wantStatus: StatusDown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.code)
			}))
			defer srv.Close()

			got := Check(t.Context(), srv.Client(), srv.URL)

			if got.Status != tt.wantStatus {
				t.Errorf("status = %s, want %s", got.Status, tt.wantStatus)
			}
		})
	}
}
