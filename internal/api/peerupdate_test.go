package api

import (
	"encoding/json"
	"testing"
)

// The web process passes an update on to the agent: "no networks" must not turn
// into "unchanged" on the way.
func TestPeerUpdatePassedOn(t *testing.T) {
	for in, want := range map[string]string{
		`{"lan":[]}`:                 `{"lan":[]}`,
		`{"lan":["192.168.1.0/24"]}`: `{"lan":["192.168.1.0/24"]}`,
		`{"disabled":true}`:          `{"disabled":true}`,
	} {
		var u PeerUpdate
		if err := json.Unmarshal([]byte(in), &u); err != nil {
			t.Fatal(err)
		}
		if out, err := json.Marshal(u); err != nil || string(out) != want {
			t.Errorf("%s became %s (%v)", in, out, err)
		}
	}
}
