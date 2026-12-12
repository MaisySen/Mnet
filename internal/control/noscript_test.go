package control_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// The operator and member pages are built entirely by script. Without it they
// must say so and offer a way back, not show an empty shell or a session check
// that can never finish.
func TestScriptDependentPagesExplainThemselvesWithoutJavaScript(t *testing.T) {
	ts, _ := testEnv(t)
	for _, path := range []string{"/admin", "/account/"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		page := string(raw)
		script := strings.Index(page, "<script>")
		if script < 0 {
			t.Fatalf("%s: page script not found", path)
		}
		static := page[:script]
		start, end := strings.Index(static, "<noscript>"), strings.Index(static, "</noscript>")
		if start < 0 || end < start {
			t.Fatalf("%s: no fallback for a browser without JavaScript", path)
		}
		fallback := static[start:end]
		if !strings.Contains(fallback, "JavaScript") || !strings.Contains(fallback, "reload") {
			t.Errorf("%s: fallback does not explain the JavaScript requirement: %q", path, fallback)
		}
		if !strings.Contains(static, `href="/"`) {
			t.Errorf("%s: no way back without JavaScript", path)
		}
		if strings.Contains(fallback, "<style") || strings.Contains(fallback, "<script") {
			t.Errorf("%s: fallback must be plain content: %q", path, fallback)
		}
		// Progress wording belongs to the script that can finish the work.
		outside := static[:start] + static[end:]
		for _, claim := range []string{"Checking your session", "Signing in...", "Loading"} {
			if strings.Contains(outside, claim) {
				t.Errorf("%s: static markup claims %q with no script to complete it", path, claim)
			}
		}
	}
}
