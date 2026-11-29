package githubapp_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gump/cotask/server/internal/githubapp"
)

// TestVerifyReadsAllPages: a person who can access more than 100
// installations has the one on the second page; an id on no page is
// ErrNoAccess.
func TestVerifyReadsAllPages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"access_token": "tok"})
	})
	mux.HandleFunc("GET /user/installations", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		n := 100
		if page == 2 {
			n = 3
		}
		list := []map[string]any{}
		for i := 0; i < n; i++ {
			list = append(list, map[string]any{"id": (page-1)*100 + i + 1, "account": map[string]any{"login": "acct"}})
		}
		json.NewEncoder(w).Encode(map[string]any{"installations": list})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := &githubapp.Client{ClientID: "id", ClientSecret: "secret", WebURL: srv.URL, APIURL: srv.URL}

	in, err := c.Verify(context.Background(), "code", 102)
	if err != nil || in.ID != 102 || in.Account.Login != "acct" {
		t.Fatalf("an installation on the second page: %+v %v", in, err)
	}
	if _, err := c.Verify(context.Background(), "code", 104); !errors.Is(err, githubapp.ErrNoAccess) {
		t.Fatalf("an id on no page: %v", err)
	}
	if _, err := (&githubapp.Client{}).Verify(context.Background(), "code", 1); err == nil {
		t.Fatal("a client without credentials verified an installation")
	}
}
