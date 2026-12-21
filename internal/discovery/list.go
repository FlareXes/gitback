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

// fetchPage gets one page of a listing and returns the clone URLs on it, with
// GitHub's response, which carries the next page number, the rate limit and
// the token's expiry. next is the page to fetch: 0 for the first page, then
// the NextPage that GitHub returned. It must return what GitHub sent along with
// any error, because the caller uses the response to explain a rejected token.
// This is the only code that differs between listing repositories and listing
// gists.
type fetchPage func(ctx context.Context, next int) (urls []string, resp *github.Response, err error)

// errPageTimeout means GitHub did not answer a page request in time. It does
// not wrap context.DeadlineExceeded, because domain.IsCancelled treats that
// as the person stopping the run and the command would report an
// interruption. A timeout is a failure and must be reported as one.
var errPageTimeout = errors.New("github did not answer in time")

// fetcher returns the fetchPage for a kind: the real one for GitHub, or the
// one a test put in c.pages.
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

// fetchRepositoryPage lists one page of the repositories the token can see,
// 100 to a page, with the filters from repositoryListOptions. It returns each
// repository's HTTPS clone URL. The urls come back together with the error,
// as the fetchPage contract wants.
func (c *Client) fetchRepositoryPage(ctx context.Context, next int) ([]string, *github.Response, error) {

	opt := repositoryListOptions(c.cfg.GitHub.Affiliation, next)

	repos, resp, err := c.api.Repositories.ListByAuthenticatedUser(ctx, opt)

	urls := make([]string, 0, len(repos))
	for _, repo := range repos {
		urls = append(urls, repo.GetCloneURL())
	}

	return urls, resp, err
}

// fetchGistPage lists one page of the token user's own gists, 100 to a page,
// and returns each gist's git pull URL, which is its HTTPS clone URL. Gists have
// no affiliation to filter on: the listing is the user's own, and starred
// gists are a separate API.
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
// page, and returns them with the last response, which carries the token's
// expiry. It is the one paging loop for both kinds; only the fetcher differs.
//
// Each page is requested with its own deadline (pageTimeout), so a stalled
// connection becomes an error and not a hang. The loop follows GitHub's
// NextPage until it is 0. Every URL is checked with domain.ParseCloneURL, and
// one URL that is not a plain GitHub clone URL fails the whole listing instead
// of being skipped: a quietly shorter inventory would be a backup with a hole
// in it.
//
// It returns an error, and no repos, if any page fails. The error says which
// resource and page. A rejected token gets ghauth.Diagnose's explanation; a
// timeout is errPageTimeout; anything else wraps the original error. The
// duplicates GitHub can return when pages shift during a listing are removed
// (domain.Dedupe) before the result is returned.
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

			// A rejected token gets a real explanation in place of go-github's
			// raw text (such as "Bad credentials").
			if msg, ok := ghauth.Diagnose(err, resp); ok {
				return DiscoverResult{}, nil, fmt.Errorf("list %s page=%d: %s", resource, page, msg)
			}

			return DiscoverResult{}, nil, fmt.Errorf("list %s page=%d: %w", resource, page, err)
		}

		lastResponse = resp

		for _, url := range urls {

			// The inventory must hold only URLs GitBack is willing to clone, so
			// what GitHub returned is checked and not trusted.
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

		// GitHub sets NextPage to 0 on the last page.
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

// warnIfTokenExpiring shows a warning and logs one when the token GitHub just
// accepted expires within ghauth.WarnWindow or has expired, so it can be
// renewed before a backup fails. It reads the expiry from resp, the response of
// a request that succeeded, so a token that works but is about to lapse is
// caught. A response without an expiry (classic tokens) gives no warning.
//
// The log entry records the date and the whole days remaining, where an
// expired token counts as 0.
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
