// Package githubapp verifies an installation of the GitHub App with GitHub.
// The setup URL gets a code of the person who installed the App; the client
// changes the code for a user token and asks GitHub which installations of
// the App the person can access.
package githubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNoAccess is the error of an installation that the person cannot access,
// or that does not exist.
var ErrNoAccess = errors.New("the person cannot access the installation")

// Installation is what GitHub says about an installation that a person can
// access.
type Installation struct {
	ID                  int64      `json:"id"`
	Account             Account    `json:"account"`
	RepositorySelection string     `json:"repository_selection"`
	SuspendedAt         *time.Time `json:"suspended_at"`
}

// Account is the user or organization of an installation.
type Account struct {
	Login     string `json:"login"`
	Type      string `json:"type"`
	AvatarURL string `json:"avatar_url"`
}

// Client is the OAuth client of the App. It is safe for concurrent use.
type Client struct {
	ClientID     string
	ClientSecret string
	WebURL       string       // empty is https://github.com
	APIURL       string       // empty is https://api.github.com
	HTTP         *http.Client // nil is a client with a timeout
}

// Configured tells if the client has the credentials to verify.
func (c *Client) Configured() bool {
	return c != nil && c.ClientID != "" && c.ClientSecret != ""
}

// maxPages limits the pages of installations that Verify reads: 1000
// installations that one person can access is more than enough.
const maxPages = 10

// Verify returns the installation id when the person of the code can access
// it, else ErrNoAccess. Any other error means that GitHub did not answer as
// expected, and the installation is not verified either.
func (c *Client) Verify(ctx context.Context, code string, id int64) (*Installation, error) {
	if !c.Configured() {
		return nil, errors.New("the server has no OAuth client of the GitHub App")
	}
	if code == "" {
		return nil, errors.New("GitHub sent no code: enable \"Request user authorization (OAuth) during installation\"")
	}
	token, err := c.userToken(ctx, code)
	if err != nil {
		return nil, err
	}
	for page := 1; page <= maxPages; page++ {
		var body struct {
			Installations []Installation `json:"installations"`
		}
		path := "/user/installations?per_page=100&page=" + strconv.Itoa(page)
		if err := c.get(ctx, token, path, &body); err != nil {
			return nil, err
		}
		for _, in := range body.Installations {
			if in.ID == id {
				return &in, nil
			}
		}
		if len(body.Installations) < 100 {
			break
		}
	}
	return nil, ErrNoAccess
}

// userToken changes the code of the setup URL for a user token.
func (c *Client) userToken(ctx context.Context, code string) (string, error) {
	form := url.Values{"client_id": {c.ClientID}, "client_secret": {c.ClientSecret}, "code": {code}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base(c.WebURL, "https://github.com")+"/login/oauth/access_token",
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("the token of the code: %d: %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK || body.AccessToken == "" {
		return "", fmt.Errorf("the token of the code: %d %s", resp.StatusCode, body.Error)
	}
	return body.AccessToken, nil
}

func (c *Client) get(ctx context.Context, token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base(c.APIURL, "https://api.github.com")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %d", path, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultHTTP
}

var defaultHTTP = &http.Client{Timeout: 15 * time.Second}

func base(u, def string) string {
	if u == "" {
		return def
	}
	return strings.TrimRight(u, "/")
}
