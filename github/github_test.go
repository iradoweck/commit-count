package github

import (
	"encoding/json"
	"testing"
)

// TestParseUserHandlesNulls guards the historical panic: the old
// map[string]interface{} parsing crashed when GitHub returned null for
// name/company or empty organizations. With typed structs these must decode to
// zero values instead.
func TestParseUserHandlesNulls(t *testing.T) {
	raw := `{
	  "data": {
	    "search": {
	      "userCount": 1,
	      "edges": [
	        {
	          "cursor": "abc",
	          "node": {
	            "__typename": "User",
	            "login": "octocat",
	            "avatarUrl": "https://example.com/a.png",
	            "name": null,
	            "company": null,
	            "organizations": { "nodes": [] },
	            "followers": { "totalCount": 5 },
	            "contributionsCollection": {
	              "contributionCalendar": { "totalContributions": 10 },
	              "totalCommitContributions": 4,
	              "totalPullRequestContributions": 2,
	              "restrictedContributionsCount": 3
	            }
	          }
	        }
	      ]
	    }
	  }
	}`

	var resp graphQLResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if resp.Data == nil {
		t.Fatal("expected data, got nil")
	}
	edges := resp.Data.Search.Edges
	if len(edges) != 1 {
		t.Fatalf("expected 1 edge, got %d", len(edges))
	}

	user := toUser(edges[0].Node)
	if user.Login != "octocat" {
		t.Errorf("login = %q, want octocat", user.Login)
	}
	if user.Name != "" || user.Company != "" {
		t.Errorf("expected empty name/company for null fields, got name=%q company=%q", user.Name, user.Company)
	}
	if len(user.Organizations) != 0 {
		t.Errorf("expected no organizations, got %v", user.Organizations)
	}
	if user.PublicContributionCount != 7 { // 10 total - 3 restricted
		t.Errorf("public contributions = %d, want 7", user.PublicContributionCount)
	}
	if user.PrivateContributionCount != 3 {
		t.Errorf("private contributions = %d, want 3", user.PrivateContributionCount)
	}
	if user.CommitsCount != 4 {
		t.Errorf("commits = %d, want 4", user.CommitsCount)
	}
	if user.PullRequestsCount != 2 {
		t.Errorf("pull requests = %d, want 2", user.PullRequestsCount)
	}
}

// TestParseSkipsNonUserNodes ensures the search result can contain non-User
// typenames (e.g. organizations) without breaking decoding.
func TestParseSkipsNonUserNodes(t *testing.T) {
	raw := `{"data":{"search":{"userCount":2,"edges":[
	  {"cursor":"a","node":{"__typename":"Organization"}},
	  {"cursor":"b","node":{"__typename":"User","login":"alice","followers":{"totalCount":1},"organizations":{"nodes":[{"login":"acme"}]},"contributionsCollection":{"contributionCalendar":{"totalContributions":1}}}}
	]}}}`

	var resp graphQLResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	var logins []string
	for _, edge := range resp.Data.Search.Edges {
		if edge.Node.Typename != "User" {
			continue
		}
		logins = append(logins, toUser(edge.Node).Login)
	}

	if len(logins) != 1 || logins[0] != "alice" {
		t.Errorf("expected only [alice], got %v", logins)
	}
}
