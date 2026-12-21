package store

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/flarexes/gitback/internal/domain"
)

// An inventory file is the list of repos `gitback discover` found, one
// clone URL per line, so a person can read it or grep it. In memory the
// list is []domain.Repo; the URL text exists only in this file.

// WriteInventory replaces the inventory file at path with repos, one clone
// URL per line, in the order given. `gitback discover` is the only writer.
// The replacement is atomic, so a sync reading the file at the same time sees
// the old list or the new one, never a partial one.
func WriteInventory(path string, repos []domain.Repo) error {

	return AtomicWriteFile(
		path,
		0600,
		func(w io.Writer) error {

			for _, repo := range repos {

				if _, err := fmt.Fprintln(w, repo.CloneURL()); err != nil {

					return fmt.Errorf(
						"write inventory file %s: %w",
						path,
						err,
					)
				}
			}

			return nil
		},
	)
}

// ReadInventory reads an inventory file of the given kind. Blank lines are
// skipped. A line that is not a valid clone URL for that kind is an error
// that names the file and line: guessing would back up the wrong thing, and
// skipping would silently stop backing something up. A repo listed more than
// once is returned once.
func ReadInventory(path string, kind domain.Kind) ([]domain.Repo, error) {

	file, err := os.Open(path)

	if err != nil {
		return nil, err
	}

	defer file.Close()

	var repos []domain.Repo
	scanner := bufio.NewScanner(file)

	for lineNo := 1; scanner.Scan(); lineNo++ {

		line := strings.TrimSpace(scanner.Text())

		if line == "" {
			continue
		}

		repo, err := domain.ParseCloneURL(kind, line)
		if err != nil {
			return nil, fmt.Errorf("inventory file %s line %d: %w", path, lineNo, err)
		}

		repos = append(repos, repo)
	}

	if err := scanner.Err(); err != nil {

		return nil, fmt.Errorf(
			"scan inventory file %s: %w",
			path,
			err,
		)
	}

	return domain.Dedupe(repos), nil
}
