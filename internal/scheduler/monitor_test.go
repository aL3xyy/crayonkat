package scheduler

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []Monitor
		wantErr bool
	}{
		{
			name: "valid",
			input: `[
				{"name": "blog", "target": "https://example.com", "interval": "1m"},
				{"name": "db port", "target": "tcp://example.com:5432", "interval": "30s"}
			]`,
			want: []Monitor{
				{Name: "blog", Target: "https://example.com", Interval: time.Minute},
				{Name: "db port", Target: "tcp://example.com:5432", Interval: 30 * time.Second},
			},
		},
		{
			name:  "default interval",
			input: `[{"name": "blog", "target": "https://example.com"}]`,
			want:  []Monitor{{Name: "blog", Target: "https://example.com", Interval: time.Minute}},
		},
		{name: "too short", input: `[{"name": "a", "target": "https://example.com", "interval": "5s"}]`, wantErr: true},
		{name: "bad interval", input: `[{"name": "a", "target": "https://example.com", "interval": "soon"}]`, wantErr: true},
		{name: "no target", input: `[{"name": "a"}]`, wantErr: true},
		{name: "bad target", input: `[{"name": "a", "target": "example.com"}]`, wantErr: true},
		{name: "same name twice", input: `[{"name": "a", "target": "https://example.com"}, {"name": "a", "target": "dns://example.com"}]`, wantErr: true},
		{name: "no name", input: `[{"target": "https://example.com"}]`, wantErr: true},
		{name: "unknown field", input: `[{"name": "a", "target": "https://example.com", "intervall": "30s"}]`, wantErr: true},
		{name: "empty list", input: `[]`, wantErr: true},
		{name: "not JSON", input: `hello`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(strings.NewReader(tt.input))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Load() = %v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Load() = %v, want %v", got, tt.want)
			}
		})
	}
}
