package domain

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// Kind says what sort of GitHub thing a Repo is. GitHub repositories and gists
// are both bare git repositories that GitBack mirrors the same way; Kind is
// the only place they differ (host, URL shape, directory on disk).
type Kind string

const (
	KindRepository Kind = "repository"
	KindGist       Kind = "gist"
)

// DirName is the directory, directly under the mirror root, that holds
// every mirror of this kind: "repositories" or "gists".
func (k Kind) DirName() string {
	if k == KindGist {
		return "gists"
	}
	return "repositories"
}

// Hosts GitBack will clone from. A clone URL naming any other host is
// rejected, so an edited inventory file can never point git (and the
// GitHub token that GIT_ASKPASS hands it) at a different server.
const (
	repositoryHost = "github.com"
	gistHost       = "gist.github.com"
)

// gistKeyPrefix is the first half of a gist's Key, "gist/<id>".
const gistKeyPrefix = "gist"

// mirrorSuffix is the ".git" that ends every clone URL path and every
// mirror directory name.
const mirrorSuffix = ".git"

// Allowed characters. These are deliberately a little wider than what
// GitHub itself issues, and deliberately narrow enough that a name can
// never contain a path separator or be "." or "..". That is what makes it
// safe to use as a directory name.
var (
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	gistIDRegexp = regexp.MustCompile(`^[A-Za-z0-9]+$`)
)

// Repo identifies one GitHub repository or gist. It is a small comparable
// value: use it as a map key, pass it by value.
//
// For a repository, Owner and Name are the two halves of "owner/name".
// For a gist there is no owner in its clone URL, so Owner is empty and
// Name is the gist ID.
//
// Build a Repo with ParseCloneURL or FromRelPath, which validate their
// input. A Repo written as a struct literal is not checked; that is fine in
// tests, but production code should not need it.
type Repo struct {
	Kind  Kind
	Owner string
	Name  string
}

// newRepo is the one place the character rules above are applied.
func newRepo(kind Kind, owner, name string) (Repo, error) {

	switch kind {

	case KindRepository:
		// "gist" is refused as an owner because Key() writes gists as
		// "gist/<id>"; allowing it would let a repository and a gist share a key.
		// github.com/gist is GitHub's own gist site, so no real account has it.
		if !ownerPattern.MatchString(owner) || owner == gistKeyPrefix {
			return Repo{}, fmt.Errorf("invalid repository owner %q", owner)
		}
		if !namePattern.MatchString(name) || name == "." || name == ".." {
			return Repo{}, fmt.Errorf("invalid repository name %q", name)
		}

	case KindGist:
		if owner != "" {
			return Repo{}, fmt.Errorf("a gist has no owner, got %q", owner)
		}
		if !gistIDRegexp.MatchString(name) {
			return Repo{}, fmt.Errorf("invalid gist id %q", name)
		}

	default:
		return Repo{}, fmt.Errorf("unknown kind %q", kind)
	}

	return Repo{Kind: kind, Owner: owner, Name: name}, nil
}

// ParseCloneURL turns a GitHub clone URL, as listed in the inventory files,
// into a Repo. It is the only function in GitBack that reads a clone URL.
//
// It accepts exactly the form GitHub's API returns and CloneURL produces:
//
//	https://github.com/<owner>/<name>.git   (KindRepository)
//	https://gist.github.com/<id>.git        (KindGist)
//
// Anything else (another host, http, credentials in the URL, a query, extra
// path segments, a missing ".git") is an error rather than a guess.
func ParseCloneURL(kind Kind, raw string) (Repo, error) {

	u, err := url.Parse(raw)
	if err != nil {
		return Repo{}, fmt.Errorf("parse clone url %q: %w", raw, err)
	}

	wantHost := repositoryHost
	if kind == KindGist {
		wantHost = gistHost
	}

	if u.Scheme != "https" || u.Host != wantHost || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return Repo{}, fmt.Errorf("clone url %q is not an https://%s URL", raw, wantHost)
	}

	path := strings.TrimPrefix(u.Path, "/")

	if !strings.HasSuffix(path, mirrorSuffix) {
		return Repo{}, fmt.Errorf("clone url %q does not end in %s", raw, mirrorSuffix)
	}
	path = strings.TrimSuffix(path, mirrorSuffix)

	parts := strings.Split(path, "/")

	var owner, name string
	switch {
	case kind == KindRepository && len(parts) == 2:
		owner, name = parts[0], parts[1]
	case kind == KindGist && len(parts) == 1:
		name = parts[0]
	default:
		return Repo{}, fmt.Errorf("clone url %q has an unexpected path", raw)
	}

	r, err := newRepo(kind, owner, name)
	if err != nil {
		return Repo{}, fmt.Errorf("clone url %q: %w", raw, err)
	}

	return r, nil
}

// FromRelPath is the inverse of RelPath: it turns a mirror's path relative
// to the mirror root back into a Repo. Scanning the disk for mirrors uses
// it, so what is found on disk and what is listed in the inventory are
// compared as the same kind of value.
//
// It accepts "repositories/<owner>/<name>.git" and "gists/<id>.git".
func FromRelPath(rel string) (Repo, error) {

	parts := strings.Split(filepath.ToSlash(rel), "/")

	// The ".git" belongs to the last part only: the directory names above it
	// ("repositories", the owner) never carry it.
	if n := len(parts); n > 0 && strings.HasSuffix(parts[n-1], mirrorSuffix) {
		parts[n-1] = strings.TrimSuffix(parts[n-1], mirrorSuffix)
	} else {
		return Repo{}, fmt.Errorf("mirror path %q does not end in %s", rel, mirrorSuffix)
	}

	switch {
	case len(parts) == 3 && parts[0] == KindRepository.DirName():
		return newRepo(KindRepository, parts[1], parts[2])
	case len(parts) == 2 && parts[0] == KindGist.DirName():
		return newRepo(KindGist, "", parts[1])
	}

	return Repo{}, fmt.Errorf("mirror path %q is not repositories/<owner>/<name>.git or gists/<id>.git", rel)
}

// Key is the short name used wherever a person or a log line needs to say
// which repo: "alice/utils" for a repository, "gist/<id>" for a gist.
// It is unique across both kinds, because newRepo refuses "gist" as an
// owner. Letters keep the case they were given.
//
// Key is for display and for state files. It is not a path: use RelPath for
// that.
func (r Repo) Key() string {
	if r.Kind == KindGist {
		return gistKeyPrefix + "/" + r.Name
	}
	return r.Owner + "/" + r.Name
}

// CloneURL is the URL git clones from. It is rebuilt from the fields (never
// kept from the input), so its host is always one of the pinned GitHub hosts.
func (r Repo) CloneURL() string {
	if r.Kind == KindGist {
		return "https://" + gistHost + "/" + r.Name + mirrorSuffix
	}
	return "https://" + repositoryHost + "/" + r.Owner + "/" + r.Name + mirrorSuffix
}

// RelPath is where this repo's mirror lives, relative to the mirror root:
// "repositories/<owner>/<name>.git" or "gists/<id>.git".
func (r Repo) RelPath() string {
	if r.Kind == KindGist {
		return filepath.Join(r.Kind.DirName(), r.Name+mirrorSuffix)
	}
	return filepath.Join(r.Kind.DirName(), r.Owner, r.Name+mirrorSuffix)
}

// Dedupe returns repos without repeats, keeping the first of each and the
// original order.
//
// A listing can name a repo twice (GitHub's pages shift when a repo is
// created or pushed to while they are being fetched) and so can an inventory
// someone edited by hand. Two entries for one repo would put two workers on
// the same mirror directory at once, so every list of repos is passed through
// here before anything works from it.
func Dedupe(repos []Repo) []Repo {

	seen := make(map[Repo]struct{}, len(repos))
	unique := make([]Repo, 0, len(repos))

	for _, repo := range repos {
		if _, ok := seen[repo]; ok {
			continue
		}
		seen[repo] = struct{}{}
		unique = append(unique, repo)
	}

	return unique
}
