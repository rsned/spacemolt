package dashboard

import (
	"strings"
	"testing"
)

func TestNavJS_SafeCorner(t *testing.T) {
	raw, err := shellFS.ReadFile("shell/nav.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sm-fullbleed", "--sm-safe-corner"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("nav.js lacks %q", want)
		}
	}
}
