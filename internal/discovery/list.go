package discovery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/ghauth"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/google/go-github/v88/github"
)

// fetchPage gets one page of a listing and returns the clone URLs on it.
// next is the page to fetch: 0 for the first page, then the NextPage that
// GitHub returned. This is the only code that differs between listing
// repositories and listing gists.
type fetchPage func(ctx context.Context, next int) (urls []string, resp *github.Response, err error)

// errPageTimeout means GitHub did not answer a page request in time. It does
// not wrap context.DeadlineExceeded, so it is reported as the failure it is
// rather than mistaken for the person interrupting the run.
var errPageTimeout = errors.New("github did not answer in time")

// fetcher returns the fetchPage for a kind.
func (c *Client) fetcher(kind domain.Kind) fetchPage {
	if c.pages != nil {
		return c.pages(kind)
	}
	if kind == domain.KindGist {
		return c.fetchGistPage
	}
	return c.fetchRepositoryPage
}

// repositoryListOptions builds the request for one page of repositories.
//
// GitHub's default for `affiliation` is all three kinds at once (owned,
// collaborator, organization member), which is why a bare listing returns
// other people's and other organizations' repositories as well as yours.
// GitBack always sends the configured value, so what is backed up is
// what the config says and not whatever GitHub's default happens to be.
// `visibility` stays "all" (public and private); GitHub rejects mixing
// `type` with either, so `type` is left out.
func repositoryListOptions(affiliation []string, next int) *github.RepositoryListByAuthenticatedUserOptions {
	return &github.RepositoryListByAuthenticatedUserOptions{
		Visibility:  "all",
		Affiliation: strings.Join(affiliation, ","),
		ListOptions: github.ListOptions{
			Page:    next,
			PerPage: 100,
		},
	}
}

func (c *Client) fetchRepositoryPage(ctx context.Context, next int) ([]string, *github.Response, error) {

	opt := repositoryListOptions(c.cfg.GitHub.Affiliation, next)

	repos, resp, err := c.api.Repositories.ListByAuthenticatedUser(ctx, opt)

	urls := make([]string, 0, len(repos))
	for _, repo := range repos {
		urls = append(urls, repo.GetCloneURL())
	}

	return urls, resp, err
}

func (c *Client) fetchGistPage(ctx context.Context, next int) ([]string, *github.Response, error) {

	opt := &github.GistListOptions{
		ListOptions: github.ListOptions{
			Page:    next,
			PerPage: 100,
		},
	}

	gists, resp, err := c.api.Gists.List(ctx, "", opt)

	urls := make([]string, 0, len(gists))
	for _, gist := range gists {
		urls = append(urls, gist.GetGitPullURL())
	}

	return urls, resp, err
}

// discoverKind lists every repo of one kind that the token can see, page by
// page. It also returns the last response, which carries the token's expiry.
func (c *Client) discoverKind(ctx context.Context, kind domain.Kind) (DiscoverResult, *github.Response, error) {

	resource := kind.DirName() // "repositories" or "gists", for messages and logs
	fetch := c.fetcher(kind)

	var all []domain.Repo
	var lastResponse *github.Response

	next := 0

	for {

		page := next + 1

		c.progress.Working(fmt.Sprintf("fetching %s, page %d", resource, page))

		pageCtx, cancel := context.WithTimeout(ctx, c.pageTimeout)
		urls, resp, err := fetch(pageCtx, next)
		timedOut := err != nil && pageCtx.Err() != nil && ctx.Err() == nil
		cancel()

		if timedOut {
			return DiscoverResult{}, nil, fmt.Errorf("list %s page=%d: %w after %s", resource, page, errPageTimeout, c.pageTimeout)
		}

		if err != nil {

			// Give a real explanation when the failure is GitHub
			// rejecting the token, rather than letting go-github's raw
			// error text (e.g. "Bad credentials").
			if msg, ok := ghauth.Diagnose(err, resp); ok {
				return DiscoverResult{}, nil, fmt.Errorf("list %s page=%d: %s", resource, page, msg)
			}

			return DiscoverResult{}, nil, fmt.Errorf("list %s page=%d: %w", resource, page, err)
		}

		lastResponse = resp

		for _, url := range urls {

			// ParseCloneURL checks the URL GitHub returned, so the
			// inventory only ever holds repos GitBack can mirror.
			repo, err := domain.ParseCloneURL(kind, url)
			if err != nil {
				return DiscoverResult{}, nil, fmt.Errorf("list %s page=%d: %w", resource, page, err)
			}

			all = append(all, repo)
		}

		c.logger.Emit(
			logging.Events.GitHub.PageFetched,
			logging.WithDetails(map[string]any{
				"resource":     resource,
				"page":         page,
				"items":        len(urls),
				"total_so_far": len(all),
			}),
		)

		// No more pages
		if resp.NextPage == 0 {
			break
		}

		next = resp.NextPage
	}

	return DiscoverResult{
		Repos:     domain.Dedupe(all),
		RateLimit: lastResponse.Rate,
	}, lastResponse, nil
}

// warnIfTokenExpiring prints and logs a warning when the token GitHub just
// used is about to expire, so the user can renew it before a backup fails.
func (c *Client) warnIfTokenExpiring(resp *github.Response) {

	status, expiresAt := ghauth.CheckExpiration(resp)

	if status != ghauth.ExpiringSoon && status != ghauth.Expired {
		return
	}

	now := time.Now()
	days := int(expiresAt.Sub(now).Hours() / 24)
	if status == ghauth.Expired || days < 0 {
		days = 0
	}

	c.progress.Warnf(
		"GitHub token %s. Run `gitback init --force` with a new token.",
		ghauth.DescribeExpiry(expiresAt, now),
	)

	c.logger.Emit(
		logging.Events.GitHub.TokenExpiringSoon,
		logging.WithDetails(map[string]any{
			"expires_at":     domain.Wall(expiresAt),
			"days_remaining": days,
		}),
	)
}
