package providers

import (
	"encoding/json"
	"testing"
)

func TestIntFieldClampsHugeExpiresIn(t *testing.T) {
	cases := []string{
		`{"expires_in": 9223372036854775807}`,
		`{"expires_in": 99999999999999999999999999}`,
		`{"expires_in": "99999999999999999999999999"}`,
	}
	for _, raw := range cases {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		got := intField(m, "expires_in")
		if got != maxTokenExpiresInSecs {
			t.Fatalf("raw=%s: got %d, want %d", raw, got, maxTokenExpiresInSecs)
		}
	}
}
