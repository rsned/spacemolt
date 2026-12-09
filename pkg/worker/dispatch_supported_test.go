package worker

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestSupportedCoversRunVerbs keeps the supported set in step with the verbs
// Run dispatches. fleet-do validates commands against Supports, so a verb Run
// handles but supported omits is refused there although a schedule runs it.
func TestSupportedCoversRunVerbs(t *testing.T) {
	src, err := os.ReadFile("dispatch.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	start := strings.Index(body, "func (d *WorkerDispatch) Run(")
	if start < 0 {
		t.Fatal("Run not found in dispatch.go")
	}
	end := strings.Index(body[start:], "\n}\n")
	if end < 0 {
		t.Fatal("end of Run not found")
	}
	caseRe := regexp.MustCompile(`(?m)^\s*case ((?:"[a-z_0-9]+",?\s*)+):`)
	verbRe := regexp.MustCompile(`"([a-z_0-9]+)"`)
	d := &WorkerDispatch{}
	n := 0
	for _, c := range caseRe.FindAllStringSubmatch(body[start:start+end], -1) {
		for _, v := range verbRe.FindAllStringSubmatch(c[1], -1) {
			n++
			if !d.Supports(v[1]) {
				t.Errorf("Run handles %q but supported omits it", v[1])
			}
		}
	}
	if n < 50 {
		t.Fatalf("parsed only %d verbs from Run; the parser is stale", n)
	}
}
