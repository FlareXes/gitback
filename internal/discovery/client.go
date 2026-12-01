// internal/discovery/client.go

package discovery

import (
	"fmt"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/ghauth"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
	"github.com/google/go-github/v88/github"
)

type Client struct {
	cfg    *config.Config
	paths  store.Paths
	logger *logging.Logger
	api    *github.Client

	// progress receives the lines shown to the person running discovery.
	// Nil discards them.
	progress domain.Progress
}

func New(cfg *config.Config, paths store.Paths, logger *logging.Logger, progress domain.Progress) (*Client, error) {
	token, err := config.ReadToken(paths, logger)
	if err != nil {
		return nil, fmt.Errorf("read github token: %w", err)
	}

	api, err := ghauth.NewClient(token)
	if err != nil {
		return nil, err
	}

	return &Client{cfg: cfg, paths: paths, logger: logger, api: api, progress: progress}, nil
}
