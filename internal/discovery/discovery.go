package discovery

import (
	"context"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
	"github.com/google/go-github/v88/github"
)

// DiscoverResult is what listing one kind produced: the repos, in the order
// GitHub returned them with duplicates removed, and the API rate limit as of
// the last page fetched, which the log records.
type DiscoverResult struct {
	Repos     []domain.Repo
	RateLimit github.Rate
}

// Discover refreshes the inventory: it lists the repositories the token can
// see, and the gists when gist backup is on, and writes each list to its
// inventory file. It clones nothing.
//
// It runs as the Discover stage. The kinds go one after the other, and each
// kind is all or nothing: its inventory file is replaced only after every page
// was fetched and every URL checked, so a failure part-way leaves the previous
// inventory as it was, and sync keeps working from it. If the repositories
// succeed and the gists then fail, the repository inventory is already new;
// the error is returned and the stage is not finished.
//
// When gist backup is off the gist inventory is not touched, neither emptied
// nor refreshed.
//
// On success it reports the counts as the stage's result and logs a summary.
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

// discoverAndSave does the whole job for one kind: list it from GitHub, warn
// if the token is about to expire, write the inventory file, and log what was
// done. It returns how many repos were written. Nothing is written if the
// listing fails.
func (c *Client) discoverAndSave(ctx context.Context, kind domain.Kind) (int, error) {

	result, lastResponse, err := c.discoverKind(ctx, kind)
	if err != nil {
		return 0, err
	}

	// Both kinds use the same token, so the expiry warning is shown once, with
	// the repositories (which are always listed).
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

// logDiscovery writes the three log entries that record a finished listing:
// the inventory file was written, the discovery of this resource completed,
// and where the API rate limit stands, so a log shows how close a large
// account is to GitHub's limit. resource is "repositories" or "gists".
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
