package update

import "testing"

func TestLabel(t *testing.T) {
	for in, want := range map[string]string{
		"v0.2.1":  "0.2.1 Beta",
		"v0.10.0": "0.10.0 Beta",
		"v1.0.0":  "1.0.0",
		"v0.2.2-0.20261222051909-95ab9df5d8fd+dirty": "0.2.2 Dev",
		"v0.2.1+dirty":                       "0.2.1 Dev", // Not what was released.
		"v0.0.0-20261222051909-95ab9df5d8fd": "Dev",       // No tag to be found.
		"dev":                                "Dev",
	} {
		if got := Label(in); got != want {
			t.Errorf("Label(%q) = %q, want %q", in, got, want)
		}
	}
}
