package agent

import "testing"

func TestFailureReason(t *testing.T) {
	trace := "file:///codex.js:108\n  throw new Error(\n\nError: Missing optional dependency. Reinstall Codex\n    at find (codex.js:108:9)\n\nNode.js v22.19.0\n"
	cases := []struct{ stderr, fallback, want string }{
		{trace, "exit status 1", "Error: Missing optional dependency. Reinstall Codex"},
		{"warming up\nno such model\n", "exit status 1", "no such model"},
		{"  \n", "exit status 1", "exit status 1"},
	}
	for _, c := range cases {
		if got := FailureReason(c.stderr, c.fallback); got != c.want {
			t.Errorf("FailureReason(%q) = %q, want %q", c.stderr, got, c.want)
		}
	}
}
