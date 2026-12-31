// Package github is a thin client for the slice of GitHub's GraphQL API that
// v1.5 sync needs: a user's pull-request contributions for one year
// (decisions/0017). It depends only on the standard library — no models, no
// store (decisions/0009); callers map its PRContribution onto records.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// defaultEndpoint is GitHub's GraphQL endpoint; overridable in tests.
const defaultEndpoint = "https://api.github.com/graphql"

// ErrUnauthorized is returned when GitHub rejects the token (HTTP 401) — the
// signal that a connection needs reconnecting (decisions/0018).
var ErrUnauthorized = errors.New("github: unauthorized")

// PRContribution is one pull request from contributionsCollection, reduced to
// the fields sync maps onto a record. State is lowercased: open | merged |
// closed. MergedAt is set only for a merged PR.
type PRContribution struct {
	Repo      string // "owner/name"
	Number    int
	Title     string
	URL       string
	State     string
	CreatedAt time.Time
	MergedAt  *time.Time
}

// Client calls the GitHub GraphQL API. The zero value is not usable; build one
// with New. HTTPClient and Endpoint are exported so tests can point it at a stub.
type Client struct {
	HTTPClient *http.Client
	Endpoint   string
}

// New returns a Client with GitHub's endpoint and a bounded HTTP timeout.
func New() *Client {
	return &Client{
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
		Endpoint:   defaultEndpoint,
	}
}

// prQuery pulls one page of a year's pull-request contributions for the
// authenticated viewer. contributionsCollection covers at most ~1 year, which
// is exactly our per-edition window.
const prQuery = `query($from: DateTime!, $to: DateTime!, $after: String) {
  viewer {
    contributionsCollection(from: $from, to: $to) {
      pullRequestContributions(first: 100, after: $after) {
        nodes {
          pullRequest {
            number title url state createdAt mergedAt
            repository { nameWithOwner }
          }
        }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
}`

// FetchPullRequests returns every pull request the authenticated user
// contributed in the given calendar year, following pagination. A 401 maps to
// ErrUnauthorized.
func (c *Client) FetchPullRequests(ctx context.Context, token string, year int) ([]PRContribution, error) {
	from := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	to := time.Date(year, time.December, 31, 23, 59, 59, 0, time.UTC).Format(time.RFC3339)

	var out []PRContribution
	var after *string
	for {
		page, err := c.fetchPage(ctx, token, from, to, after)
		if err != nil {
			return nil, err
		}
		prc := page.Data.Viewer.ContributionsCollection.PullRequestContributions
		for _, n := range prc.Nodes {
			pr := n.PullRequest
			out = append(out, PRContribution{
				Repo:      pr.Repository.NameWithOwner,
				Number:    pr.Number,
				Title:     pr.Title,
				URL:       pr.URL,
				State:     mapState(pr.State),
				CreatedAt: pr.CreatedAt,
				MergedAt:  pr.MergedAt,
			})
		}
		if !prc.PageInfo.HasNextPage || prc.PageInfo.EndCursor == "" {
			return out, nil
		}
		cursor := prc.PageInfo.EndCursor
		after = &cursor
	}
}

// graphQLResponse is the shape we decode from one page.
type graphQLResponse struct {
	Data struct {
		Viewer struct {
			ContributionsCollection struct {
				PullRequestContributions struct {
					Nodes []struct {
						PullRequest struct {
							Number     int        `json:"number"`
							Title      string     `json:"title"`
							URL        string     `json:"url"`
							State      string     `json:"state"`
							CreatedAt  time.Time  `json:"createdAt"`
							MergedAt   *time.Time `json:"mergedAt"`
							Repository struct {
								NameWithOwner string `json:"nameWithOwner"`
							} `json:"repository"`
						} `json:"pullRequest"`
					} `json:"nodes"`
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
				} `json:"pullRequestContributions"`
			} `json:"contributionsCollection"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// fetchPage posts the query for one page and decodes the response.
func (c *Client) fetchPage(ctx context.Context, token, from, to string, after *string) (*graphQLResponse, error) {
	body, err := json.Marshal(map[string]any{
		"query": prQuery,
		"variables": map[string]any{
			"from":  from,
			"to":    to,
			"after": after,
		},
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github: graphql returned %s", resp.Status)
	}

	var out graphQLResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("github: decode: %w", err)
	}
	if len(out.Errors) > 0 {
		return nil, fmt.Errorf("github: graphql error: %s", out.Errors[0].Message)
	}
	return &out, nil
}

// mapState lowercases GitHub's PR state (OPEN|CLOSED|MERGED).
func mapState(s string) string {
	switch s {
	case "MERGED":
		return "merged"
	case "CLOSED":
		return "closed"
	default:
		return "open"
	}
}
