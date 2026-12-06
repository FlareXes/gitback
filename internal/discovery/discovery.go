package discovery

import (
	"context"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
	"github.com/google/go-github/v88/github"
)

type DiscoverResult struct {
	Repos     []domain.Repo
	RateLimit github.Rate
}

func (c *Client) Discover(ctx context.Context) error {

	c.progress.StageStarted(domain.StageDiscover)

	repoCount, err := c.discoverAndSave(ctx, domain.KindRepository)
	if err != nil {
		return err
	}

	gistCount := 0

	if c.cfg.GitHub.BackupGists {

		gistCount, err = c.discoverAndSave(ctx, domain.KindGist)
		if err != nil {
			return err
		}
	}

	result := domain.Count(repoCount, "repository", "repositories")
	if c.cfg.GitHub.BackupGists {
		result += " · " + domain.Count(gistCount, "gist", "gists")
	}
	c.progress.StageFinished(domain.StageDiscover, result)

	c.logger.Emit(
		logging.Events.GitHub.DiscoverySummary,
		logging.WithDetails(map[string]any{
			"repositories": repoCount,
			"gists":        gistCount,
			"total":        repoCount + gistCount,
		}),
	)

	return nil
}

// discoverAndSave lists every repo of one kind from GitHub, writes the
// result to that kind's inventory file, and returns how many were found.
func (c *Client) discoverAndSave(ctx context.Context, kind domain.Kind) (int, error) {

	result, lastResponse, err := c.discoverKind(ctx, kind)
	if err != nil {
		return 0, err
	}

	// The same token lists both kinds, so one expiry warning is enough:
	// check it on the first listing only.
	if kind == domain.KindRepository {
		c.warnIfTokenExpiring(lastResponse)
	}

	inventoryFile := c.paths.Inventory(kind)

	if err := store.WriteInventory(inventoryFile, result.Repos); err != nil {
		return 0, err
	}

	c.logDiscovery(kind.DirName(), len(result.Repos), inventoryFile, result.RateLimit)

	return len(result.Repos), nil
}

func (c *Client) logDiscovery(
	resource string,
	count int,
	inventoryPath string,
	rate github.Rate,
) {

	c.logger.Emit(
		logging.Events.Inventory.Written,
		logging.WithDetails(map[string]any{
			"resource": resource,
			"count":    count,
			"path":     inventoryPath,
		}),
	)

	c.logger.Emit(
		logging.Events.GitHub.DiscoveryCompleted,
		logging.WithDetails(map[string]any{
			"resource": resource,
			"count":    count,
		}),
	)

	c.logger.Emit(
		logging.Events.GitHub.RateLimit,
		logging.WithDetails(map[string]any{
			"resource":  resource,
			"limit":     rate.Limit,
			"remaining": rate.Remaining,
		}),
	)
}
