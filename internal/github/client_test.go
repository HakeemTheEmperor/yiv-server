package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// stubGraphQL serves canned GraphQL pages so the client can be tested without
// touching GitHub. pages are returned in order, one per request.
func stubGraphQL(t *testing.T, status int, pages ...string) *Client {
	t.Helper()
	var i int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Error("missing Authorization header")
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if i < len(pages) {
			_, _ = w.Write([]byte(pages[i]))
			i++
			return
		}
		t.Fatalf("unexpected extra request %d", i+1)
	}))
	t.Cleanup(srv.Close)
	return &Client{HTTPClient: srv.Client(), Endpoint: srv.URL}
}

func page(hasNext bool, cursor string, nodes string) string {
	pi := `"pageInfo":{"hasNextPage":false,"endCursor":""}`
	if hasNext {
		pi = `"pageInfo":{"hasNextPage":true,"endCursor":"` + cursor + `"}`
	}
	return `{"data":{"viewer":{"contributionsCollection":{"pullRequestContributions":{"nodes":[` +
		nodes + `],` + pi + `}}}}}`
}

func prNode(repo string, num int, title, url, state, created, merged string) string {
	m := "null"
	if merged != "" {
		m = `"` + merged + `"`
	}
	return `{"pullRequest":{"number":` + itoa(num) + `,"title":"` + title + `","url":"` + url +
		`","state":"` + state + `","createdAt":"` + created + `","mergedAt":` + m +
		`,"repository":{"nameWithOwner":"` + repo + `"}}}`
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestFetchPullRequestsPaginatesAndMaps(t *testing.T) {
	c := stubGraphQL(t, http.StatusOK,
		page(true, "CUR1", prNode("octo/repo", 7, "Fix bug", "https://gh/pr/7", "MERGED", "2027-02-01T10:00:00Z", "2027-02-03T12:00:00Z")),
		page(false, "", prNode("octo/lib", 9, "Add feature", "https://gh/pr/9", "OPEN", "2027-05-01T09:00:00Z", "")),
	)

	prs, err := c.FetchPullRequests(context.Background(), "tok", 2027)
	if err != nil {
		t.Fatalf("FetchPullRequests: %v", err)
	}
	if len(prs) != 2 {
		t.Fatalf("got %d PRs across pages, want 2", len(prs))
	}

	merged := prs[0]
	if merged.Repo != "octo/repo" || merged.Number != 7 || merged.State != "merged" {
		t.Fatalf("unexpected merged PR: %+v", merged)
	}
	if merged.MergedAt == nil {
		t.Fatal("merged PR has no mergedAt")
	}
	open := prs[1]
	if open.State != "open" || open.MergedAt != nil {
		t.Fatalf("unexpected open PR: %+v", open)
	}
}

func TestFetchPullRequestsUnauthorized(t *testing.T) {
	c := stubGraphQL(t, http.StatusUnauthorized)
	if _, err := c.FetchPullRequests(context.Background(), "bad", 2027); err != ErrUnauthorized {
		t.Fatalf("got %v, want ErrUnauthorized", err)
	}
}
