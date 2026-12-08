package discovery

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/google/go-github/v88/github"
)

// testClient builds a Client whose pages come from fetch instead of GitHub.
func testClient(fetch fetchPage) *Client {
	return &Client{
		pageTimeout: time.Second,
		pages:       func(domain.Kind) fetchPage { return fetch },
	}
}

func TestDiscoverKind_followsPagesUntilNone(t *testing.T) {

	pages := map[int][]string{
		0: {"https://github.com/alice/one.git", "https://github.com/alice/two.git"},
		2: {"https://github.com/alice/three.git"},
	}
	nextOf := map[int]int{0: 2, 2: 0}

	var asked []int

	c := testClient(func(_ context.Context, next int) ([]string, *github.Response, error) {
		asked = append(asked, next)
		return pages[next], &github.Response{NextPage: nextOf[next]}, nil
	})

	result, resp, err := c.discoverKind(context.Background(), domain.KindRepository)
	if err != nil {
		t.Fatalf("discoverKind: %v", err)
	}

	if len(result.Repos) != 3 {
		t.Fatalf("got %d repos, want 3: %v", len(result.Repos), result.Repos)
	}
	if resp == nil {
		t.Fatal("the last response should be returned for its token expiry")
	}
	if len(asked) != 2 || asked[0] != 0 || asked[1] != 2 {
		t.Fatalf("pages asked = %v, want [0 2]", asked)
	}
}

func TestDiscoverKind_rejectsURLGitBackCannotMirror(t *testing.T) {

	c := testClient(func(context.Context, int) ([]string, *github.Response, error) {
		return []string{"https://evil.example/alice/one.git"}, &github.Response{}, nil
	})

	_, _, err := c.discoverKind(context.Background(), domain.KindRepository)
	if err == nil {
		t.Fatal("a clone URL outside GitHub should be rejected")
	}
}

func TestDiscoverKind_stalledPageIsATimeoutNotACancellation(t *testing.T) {

	c := testClient(func(ctx context.Context, _ int) ([]string, *github.Response, error) {
		<-ctx.Done() // a server that never answers
		return nil, nil, ctx.Err()
	})
	c.pageTimeout = 20 * time.Millisecond

	_, _, err := c.discoverKind(context.Background(), domain.KindGist)
	if err == nil {
		t.Fatal("a stalled page should fail")
	}
	if !errors.Is(err, errPageTimeout) {
		t.Fatalf("want errPageTimeout, got %v", err)
	}
	if domain.IsCancelled(err) {
		t.Fatalf("a timeout must not look like the user cancelling: %v", err)
	}
	if !strings.Contains(err.Error(), "page=1") {
		t.Fatalf("the error should say which page: %v", err)
	}
}

func TestDiscoverKind_userCancellationStaysACancellation(t *testing.T) {

	ctx, cancel := context.WithCancel(context.Background())

	c := testClient(func(ctx context.Context, _ int) ([]string, *github.Response, error) {
		cancel() // the person presses Ctrl-C mid-request
		<-ctx.Done()
		return nil, nil, ctx.Err()
	})

	_, _, err := c.discoverKind(ctx, domain.KindRepository)
	if !domain.IsCancelled(err) {
		t.Fatalf("Ctrl-C should still read as a cancellation, got %v", err)
	}
	if errors.Is(err, errPageTimeout) {
		t.Fatalf("Ctrl-C must not be reported as a timeout: %v", err)
	}
}

// GitHub's own default for `affiliation` is owner, collaborator and
// organization member together. The request must always carry the
// configured value so that default can never leak back in.
func TestRepositoryListOptions_sendsTheConfiguredAffiliation(t *testing.T) {

	tests := []struct {
		name string
		in   []string
		want string
	}{
		{"owner only", []string{"owner"}, "owner"},
		{"several", []string{"owner", "organization_member"}, "owner,organization_member"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			opt := repositoryListOptions(tt.in, 3)

			if opt.Affiliation != tt.want {
				t.Errorf("Affiliation = %q, want %q", opt.Affiliation, tt.want)
			}
			if opt.Visibility != "all" {
				t.Errorf("Visibility = %q, want all: private repositories must stay included", opt.Visibility)
			}
			if opt.Page != 3 || opt.PerPage != 100 {
				t.Errorf("page = %d, per page = %d", opt.Page, opt.PerPage)
			}
		})
	}
}

// GitHub's pages shift when a repo is created or pushed to while they are
// being fetched, so one repo can come back on two pages. It must be listed
// once, or the same mirror would be synced by two workers at once.
func TestDiscoverKind_aRepoOnTwoPagesIsListedOnce(t *testing.T) {

	pages := map[int][]string{
		0: {"https://github.com/alice/one.git", "https://github.com/alice/two.git"},
		2: {"https://github.com/alice/two.git", "https://github.com/alice/three.git"},
	}
	nextOf := map[int]int{0: 2, 2: 0}

	c := testClient(func(_ context.Context, next int) ([]string, *github.Response, error) {
		return pages[next], &github.Response{NextPage: nextOf[next]}, nil
	})

	result, _, err := c.discoverKind(context.Background(), domain.KindRepository)
	if err != nil {
		t.Fatalf("discoverKind: %v", err)
	}

	if len(result.Repos) != 3 {
		t.Fatalf("got %d repos, want 3: %v", len(result.Repos), result.Repos)
	}
}
