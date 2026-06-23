package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"most-active-github-users-counter/net"
)

const root string = "https://api.github.com/"

const graphQLEndpoint = "https://api.github.com/graphql"

// requestTimeout bounds every HTTP call so a stalled connection can't hang the
// whole run (the daily update makes hundreds of sequential requests).
const requestTimeout = 60 * time.Second

type HTTPGithubClient struct {
	wrappers   []net.Wrapper
	httpClient *http.Client
}

func (client HTTPGithubClient) Request(url string, body string) ([]byte, error) {
	httpClient := client.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}

	var req *http.Request
	var err error
	if body != "" {
		req, err = http.NewRequest("POST", url, strings.NewReader(body))
	} else {
		req, err = http.NewRequest("GET", url, nil)
	}

	if err != nil {
		return []byte{}, err
	}

	return net.Compose(client.wrappers...)(net.MakeRequester(httpClient))(req)
}

func (client HTTPGithubClient) CurrentUser() (User, error) {
	body, err := client.Request(fmt.Sprintf("%suser", root), "")
	if err != nil {
		return User{}, err
	}

	user := User{}
	if err := json.Unmarshal(body, &user); err != nil {
		return User{}, err
	}
	return user, nil
}

func (client HTTPGithubClient) User(login string) (User, error) {
	body, err := client.Request(fmt.Sprintf("%susers/%s", root, login), "")
	if err != nil {
		return User{}, err
	}

	user := User{}
	if err := json.Unmarshal(body, &user); err != nil {
		return User{}, err
	}
	return user, nil
}

// searchUsersQuery is the GraphQL document used to page through users. The
// dynamic parts (the search expression and pagination cursor) are passed as
// GraphQL variables rather than being interpolated into the document, which
// keeps the request valid even when a location contains quotes or other
// special characters.
const searchUsersQuery = `query($searchQuery: String!, $first: Int!, $after: String) {
  search(type: USER, query: $searchQuery, first: $first, after: $after) {
    userCount
    edges {
      node {
        __typename
        ... on User {
          login
          avatarUrl
          name
          company
          organizations(first: 100) {
            nodes {
              login
            }
          }
          followers {
            totalCount
          }
          contributionsCollection {
            contributionCalendar {
              totalContributions
            }
            totalCommitContributions
            totalPullRequestContributions
            restrictedContributionsCount
          }
        }
      }
      cursor
    }
  }
}`

type graphQLRequest struct {
	Query     string                 `json:"query"`
	Variables map[string]interface{} `json:"variables"`
}

type graphQLResponse struct {
	Data   *graphQLData   `json:"data"`
	Errors []graphQLError `json:"errors"`
}

type graphQLError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type graphQLData struct {
	Search searchResult `json:"search"`
}

type searchResult struct {
	UserCount int          `json:"userCount"`
	Edges     []searchEdge `json:"edges"`
}

type searchEdge struct {
	Cursor string   `json:"cursor"`
	Node   userNode `json:"node"`
}

type userNode struct {
	Typename      string `json:"__typename"`
	Login         string `json:"login"`
	AvatarURL     string `json:"avatarUrl"`
	Name          string `json:"name"`
	Company       string `json:"company"`
	Organizations struct {
		Nodes []struct {
			Login string `json:"login"`
		} `json:"nodes"`
	} `json:"organizations"`
	Followers struct {
		TotalCount int `json:"totalCount"`
	} `json:"followers"`
	ContributionsCollection struct {
		ContributionCalendar struct {
			TotalContributions int `json:"totalContributions"`
		} `json:"contributionCalendar"`
		TotalCommitContributions      int `json:"totalCommitContributions"`
		TotalPullRequestContributions int `json:"totalPullRequestContributions"`
		RestrictedContributionsCount  int `json:"restrictedContributionsCount"`
	} `json:"contributionsCollection"`
}

// toUser maps a decoded GraphQL user node into the public User type. Because
// the node is a typed struct, missing or null JSON fields decode to their zero
// value instead of panicking the way the previous map[string]interface{}
// parsing did.
func toUser(node userNode) User {
	organizations := []string{}
	for _, org := range node.Organizations.Nodes {
		organizations = append(organizations, org.Login)
	}

	contributionCount := node.ContributionsCollection.ContributionCalendar.TotalContributions
	privateContributionCount := node.ContributionsCollection.RestrictedContributionsCount

	return User{
		Login:                    node.Login,
		AvatarURL:                node.AvatarURL,
		Name:                     node.Name,
		Company:                  node.Company,
		Organizations:            organizations,
		FollowerCount:            node.Followers.TotalCount,
		ContributionCount:        contributionCount,
		PublicContributionCount:  contributionCount - privateContributionCount,
		PrivateContributionCount: privateContributionCount,
		CommitsCount:             node.ContributionsCollection.TotalCommitContributions,
		PullRequestsCount:        node.ContributionsCollection.TotalPullRequestContributions,
	}
}

func (client HTTPGithubClient) SearchUsers(query UserSearchQuery) (GithubSearchResults, error) {
	users := []User{}
	userLogins := map[string]bool{}

	totalCount := 0
	minFollowerCount := -1
	maxPerQuery := 1000
	perPage := 5
	totalUsersCount := 0

	retryCount := 0
	maxRetryCount := 10

Pages:
	for totalCount < query.MaxUsers {
		previousCursor := ""
		followerCountQueryStr := ""
		if minFollowerCount >= 0 {
			followerCountQueryStr = fmt.Sprintf(" followers:<%d", minFollowerCount)
		}
		for currentPage := 1; currentPage <= (maxPerQuery / perPage); currentPage++ {
			searchQuery := fmt.Sprintf("%s%s sort:%s-%s", query.Q, followerCountQueryStr, query.Sort, query.Order)

			var after interface{}
			if previousCursor != "" {
				after = previousCursor
			}

			requestBody, err := json.Marshal(graphQLRequest{
				Query: searchUsersQuery,
				Variables: map[string]interface{}{
					"searchQuery": searchQuery,
					"first":       perPage,
					"after":       after,
				},
			})
			if err != nil {
				return GithubSearchResults{}, fmt.Errorf("building GraphQL request: %w", err)
			}

			body, err := client.Request(graphQLEndpoint, string(requestBody))
			if err != nil {
				// Authentication/permission failures will never succeed on a
				// retry, so fail fast instead of burning the whole retry budget.
				var httpErr *net.HTTPError
				if errors.As(err, &httpErr) &&
					(httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden) {
					return GithubSearchResults{}, fmt.Errorf("GitHub API request failed: %w", err)
				}
				retryCount++
				if retryCount >= maxRetryCount {
					return GithubSearchResults{}, fmt.Errorf("too many errors making GraphQL request: %w", err)
				}
				log.Println("error making graphql request... retrying")
				time.Sleep(10 * time.Second)
				continue Pages
			}

			var response graphQLResponse
			if err := json.Unmarshal(body, &response); err != nil {
				retryCount++
				if retryCount >= maxRetryCount {
					return GithubSearchResults{}, fmt.Errorf("too many errors unmarshalling JSON response: %w", err)
				}
				log.Println("error unmarshalling JSON response... retrying")
				time.Sleep(10 * time.Second)
				continue Pages
			}

			if len(response.Errors) > 0 {
				retryCount++
				if retryCount >= maxRetryCount {
					return GithubSearchResults{}, fmt.Errorf("too many error responses from GitHub: %+v", response.Errors)
				}
				log.Printf("Received error response (retrying): %+v", response.Errors)
				time.Sleep(10 * time.Second)
				continue Pages
			}

			if response.Data == nil {
				retryCount++
				if retryCount >= maxRetryCount {
					return GithubSearchResults{}, errors.New("too many errors: response missing data element")
				}
				log.Println("Error accessing data element")
				time.Sleep(10 * time.Second)
				continue Pages
			}

			searchNode := response.Data.Search
			totalUsersCount = searchNode.UserCount
			edgeNodes := searchNode.Edges

			if len(edgeNodes) == 0 {
				break Pages
			}
			totalCount += len(edgeNodes)

			for _, edge := range edgeNodes {
				node := edge.Node
				if node.Typename != "User" {
					continue
				}

				if !userLogins[node.Login] {
					userLogins[node.Login] = true
					users = append(users, toUser(node))
				}

				previousCursor = edge.Cursor
				minFollowerCount = node.Followers.TotalCount
			}
		}
	}

	return GithubSearchResults{
		Users:                users,
		MinimumFollowerCount: minFollowerCount,
		TotalUserCount:       totalUsersCount}, nil
}

func (client HTTPGithubClient) Organizations(login string) ([]string, error) {
	url := fmt.Sprintf("https://api.github.com/users/%s/orgs", login)
	body, err := client.Request(url, "")
	if err != nil {
		return []string{}, fmt.Errorf("requesting organizations for user %q: %w", login, err)
	}
	orgResp := []OrgResponse{}
	if err := json.Unmarshal(body, &orgResp); err != nil {
		return []string{}, fmt.Errorf("parsing organizations JSON for user %q: %w", login, err)
	}
	orgs := []string{}

	for _, org := range orgResp {
		orgs = append(orgs, org.Organization)
	}

	return orgs, nil
}

type OrgResponse struct {
	Organization string `json:"login"`
}

func NewGithubClient(wrappers ...net.Wrapper) HTTPGithubClient {
	return HTTPGithubClient{
		wrappers:   wrappers,
		httpClient: &http.Client{Timeout: requestTimeout},
	}
}

type User struct {
	Login                    string
	AvatarURL                string
	Name                     string
	Company                  string
	Organizations            []string
	FollowerCount            int
	ContributionCount        int
	PublicContributionCount  int
	PrivateContributionCount int
	CommitsCount             int
	PullRequestsCount        int
}

type UserSearchQuery struct {
	Q        string
	Sort     string
	Order    string
	MaxUsers int
}

type GithubSearchResults struct {
	Users                []User
	MinimumFollowerCount int
	TotalUserCount       int
}
