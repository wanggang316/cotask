package cli

import (
	"net/url"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

func TestParsePriority(t *testing.T) {
	cases := []struct {
		in   string
		want models.Priority
	}{
		{"none", models.PriorityNone},
		{"NONE", models.PriorityNone},
		{"0", models.PriorityNone},
		{"low", models.PriorityLow},
		{"l", models.PriorityLow},
		{"1", models.PriorityLow},
		{"medium", models.PriorityMedium},
		{"med", models.PriorityMedium},
		{"high", models.PriorityHigh},
		{" High ", models.PriorityHigh},
		{"3", models.PriorityHigh},
		{"urgent", models.PriorityUrgent},
		{"u", models.PriorityUrgent},
		{"4", models.PriorityUrgent},
	}
	for _, c := range cases {
		got, err := ParsePriority(c.in)
		if err != nil {
			t.Errorf("ParsePriority(%q) unexpected error: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParsePriority(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestParsePriorityInvalid(t *testing.T) {
	for _, in := range []string{"", "critical", "5", "-1", "xyz"} {
		if _, err := ParsePriority(in); err == nil {
			t.Errorf("ParsePriority(%q) expected error, got nil", in)
		}
	}
}

func TestPriorityNameRoundTrip(t *testing.T) {
	for p := models.PriorityNone; p <= models.PriorityUrgent; p++ {
		name := PriorityName(p)
		got, err := ParsePriority(name)
		if err != nil {
			t.Fatalf("ParsePriority(%q) error: %v", name, err)
		}
		if got != p {
			t.Errorf("round-trip for %d: name=%q parsed back as %d", p, name, got)
		}
	}
}

func TestBuildQuery(t *testing.T) {
	q := TaskQuery{
		Statuses:   []string{"todo", "in_progress"},
		Priorities: []int{3, 4},
		ProjectID:  "abc123",
		Labels:     []string{"l1", "l2"},
		Search:     "bug fix",
		SortBy:     "priority",
		SortDir:    "desc",
		Limit:      10,
		Offset:     5,
	}
	parsed, err := url.ParseQuery(q.buildQuery())
	if err != nil {
		t.Fatalf("buildQuery produced invalid query: %v", err)
	}

	if got := parsed["status"]; len(got) != 2 || got[0] != "todo" || got[1] != "in_progress" {
		t.Errorf("status = %v", got)
	}
	if got := parsed["priority"]; len(got) != 2 || got[0] != "3" || got[1] != "4" {
		t.Errorf("priority = %v", got)
	}
	if got := parsed.Get("projectId"); got != "abc123" {
		t.Errorf("projectId = %q", got)
	}
	if got := parsed["label"]; len(got) != 2 {
		t.Errorf("label = %v", got)
	}
	if got := parsed.Get("search"); got != "bug fix" {
		t.Errorf("search = %q", got)
	}
	if got := parsed.Get("sortBy"); got != "priority" {
		t.Errorf("sortBy = %q", got)
	}
	if got := parsed.Get("sortDir"); got != "desc" {
		t.Errorf("sortDir = %q", got)
	}
	if got := parsed.Get("limit"); got != "10" {
		t.Errorf("limit = %q", got)
	}
	if got := parsed.Get("offset"); got != "5" {
		t.Errorf("offset = %q", got)
	}
}

func TestBuildQueryNoProject(t *testing.T) {
	// noProject must take precedence over projectId and emit noProject=true.
	q := TaskQuery{NoProject: true, ProjectID: "should-be-ignored"}
	parsed, err := url.ParseQuery(q.buildQuery())
	if err != nil {
		t.Fatalf("invalid query: %v", err)
	}
	if got := parsed.Get("noProject"); got != "true" {
		t.Errorf("noProject = %q, want true", got)
	}
	if parsed.Has("projectId") {
		t.Errorf("projectId should be omitted when noProject is set")
	}
}

func TestBuildQueryEmpty(t *testing.T) {
	if got := (TaskQuery{}).buildQuery(); got != "" {
		t.Errorf("empty TaskQuery should produce empty query, got %q", got)
	}
}

func TestLooksLikeULID(t *testing.T) {
	cases := map[string]bool{
		"01HZ8X9P2QRSTVWXYZ0123456J": true,  // 26 valid crockford chars
		"ENG-12":                     false, // human identifier
		"":                           false,
		"01HZ8X9P2QRSTVWXYZ012345":   false, // too short
		"01hz8x9p2qrstvwxyz0123456j": true,  // lowercase accepted
	}
	for in, want := range cases {
		if got := looksLikeULID(in); got != want {
			t.Errorf("looksLikeULID(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseSort(t *testing.T) {
	if by, dir, ok := parseSort("priority:desc"); !ok || by != "priority" || dir != "desc" {
		t.Errorf("parseSort(priority:desc) = %q,%q,%v", by, dir, ok)
	}
	if by, dir, ok := parseSort("title"); !ok || by != "title" || dir != "" {
		t.Errorf("parseSort(title) = %q,%q,%v", by, dir, ok)
	}
	if _, _, ok := parseSort(""); ok {
		t.Errorf("parseSort(\"\") should report ok=false")
	}
}

func TestResolveAPIURLPrecedence(t *testing.T) {
	t.Setenv("COTASK_API", "")
	cfg := &Config{APIURL: "http://config/api"}
	if got := resolveAPIURL("http://flag/api", cfg); got != "http://flag/api" {
		t.Errorf("flag should win, got %q", got)
	}
	t.Setenv("COTASK_API", "http://env/api")
	if got := resolveAPIURL("", cfg); got != "http://env/api" {
		t.Errorf("env should win over config, got %q", got)
	}
	t.Setenv("COTASK_API", "")
	if got := resolveAPIURL("", cfg); got != "http://config/api" {
		t.Errorf("config should be used, got %q", got)
	}
	if got := resolveAPIURL("", &Config{}); got != DefaultAPIURL {
		t.Errorf("default should be used, got %q", got)
	}
}
