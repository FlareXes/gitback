// internal/discover/discovery.go

package discovery

import (
	"context"
	"fmt"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/state"
	"github.com/google/go-github/v88/github"
)

type DiscoverResult struct {
	Repos     []domain.Repo
	RateLimit github.Rate
}

func (c *Client) Discover(ctx context.Context) error {

	// Repository
	result, err := c.discoverRepositories(ctx)

	if err != nil {
		return err
	}

	repoCount := len(result.Repos)

	// Save the repositories to the inventory file
	if err := state.WriteInventory(
		c.layout.RepositoryInventoryFile,
		result.Repos,
	); err != nil {

		return err
	}

	// Log discovery completion
	c.logDiscovery("repositories", repoCount, c.layout.RepositoryInventoryFile, result.RateLimit)

	// Gist
	gistCount := 0

	if c.cfg.GitHub.BackupGists {

		result, err := c.discoverGists(ctx)

		if err != nil {
			return err
		}

		gistCount = len(result.Repos)

		// Save the gists to the inventory file
		if err := state.WriteInventory(
			c.layout.GistInventoryFile,
			result.Repos,
		); err != nil {

			return err
		}

		// Log gist completion
		c.logDiscovery("gists", gistCount, c.layout.GistInventoryFile, result.RateLimit)
	}

	fmt.Println()
	fmt.Println("Repository: ", repoCount)

	if c.cfg.GitHub.BackupGists {
		fmt.Println("Gist:       ", gistCount)
	}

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

func (c *Client) logDiscovery(
	resource string,
	count int,
	inventoryPath string,
	rate github.Rate,
) {

	c.logger.Emit(
		logging.Events.GitHub.InventoryLoaded,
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
