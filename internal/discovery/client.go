package discovery

import (
	"fmt"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/ghauth"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
	"github.com/google/go-github/v88/github"
)

// defaultPageTimeout bounds one request for one page of a listing. A page is
// at most 100 items, so a minute is generous; without a bound a stalled
// connection would hang `gitback run` forever, holding the run lock.
const defaultPageTimeout = 60 * time.Second

// Client talks to GitHub on behalf of one discovery run. It holds the
// authenticated API client and what discovery needs around it: the config
// (which kinds to list, and the affiliation), the paths of the inventory
// files, a logger and a progress sink. Build it with New, call Discover once,
// and drop it; it keeps no state between runs.
type Client struct {
	cfg    *config.Config
	paths  store.Paths
	logger *logging.Logger
	api    *github.Client

	// pageTimeout bounds each page request.
	pageTimeout time.Duration

	// pages returns the page fetcher for a kind. Tests replace it so paging
	// can be exercised without GitHub; nil means the real fetchers.
	pages func(domain.Kind) fetchPage

	// progress receives the lines shown to the person running discovery.
	// Nil discards them.
	progress domain.Progress
}

// New builds a Client. It reads the GitHub token (from GITBACK_TOKEN or the
// token file, see config.ReadToken) and makes the API client from it, so a
// missing token fails here, before any network call. It does not contact
// GitHub; the first request is made by Discover.
//
// progress may be nil, and then discovery runs silently.
func New(cfg *config.Config, paths store.Paths, logger *logging.Logger, progress domain.Progress) (*Client, error) {
	token, err := config.ReadToken(paths, logger)
	if err != nil {
		return nil, fmt.Errorf("read github token: %w", err)
	}

	api, err := ghauth.NewClient(token)
	if err != nil {
		return nil, err
	}

	return &Client{cfg: cfg, paths: paths, logger: logger, api: api, progress: progress, pageTimeout: defaultPageTimeout}, nil
}
