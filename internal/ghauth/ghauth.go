package ghauth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/google/go-github/v88/github"
)

// ExpirationHeader is the header GitHub sets on an authenticated API
// response when the token in use has an expiration configured. Only
// fine-grained personal access tokens carry this, and only when an
// expiration was actually set — a classic PAT, or a fine-grained token
// with "no expiration" enabled, never has it.
const ExpirationHeader = "github-authentication-token-expiration"

// WarnWindow is how far in advance to start warning about an upcoming
// expiration.
const WarnWindow = 14 * 24 * time.Hour // 14 days

// expirationLayout is the exact format GitHub uses for the header
// value, e.g. "2026-10-15 00:00:00 UTC".
const expirationLayout = "2006-01-02 15:04:05 MST"

// ParseExpiration reads and parses ExpirationHeader off resp. ok is
// false whenever there's nothing usable: a nil response (e.g. a
// network-level failure that never reached GitHub), a missing header,
// or a value in an unrecognized shape. Callers must treat ok=false as
// "no information available," never as "the token is fine" — most
// tokens simply never carry this header.
func ParseExpiration(resp *github.Response) (time.Time, bool) {

	if resp == nil || resp.Response == nil {
		return time.Time{}, false
	}

	raw := resp.Header.Get(ExpirationHeader)
	if raw == "" {
		return time.Time{}, false
	}

	expiresAt, err := time.Parse(expirationLayout, raw)
	if err != nil {
		return time.Time{}, false
	}

	return expiresAt, true
}

// ExpiryStatus classifies how urgent a token's expiration is.
type ExpiryStatus int

const (
	// NoExpiryInfo means ParseExpiration found nothing to report.
	NoExpiryInfo ExpiryStatus = iota
	ExpiryOK
	ExpiringSoon
	Expired
)

// CheckExpiration classifies resp's token expiration, if any is
// present at all.
func CheckExpiration(resp *github.Response) (status ExpiryStatus, expiresAt time.Time) {

	expiresAt, ok := ParseExpiration(resp)
	if !ok {
		return NoExpiryInfo, time.Time{}
	}

	switch {
	case time.Now().After(expiresAt):
		return Expired, expiresAt
	case time.Until(expiresAt) <= WarnWindow:
		return ExpiringSoon, expiresAt
	default:
		return ExpiryOK, expiresAt
	}
}

// DescribeExpiry says when a token expires, or expired, in words for a person:
// "expired on 2 Jan 2026", "expires on 9 Jan 2026 (in 3 day(s))" or
// "expires on 9 Jan 2026 (within a day)". A token that has already expired is
// never described with a negative number of days.
func DescribeExpiry(expiresAt, now time.Time) string {
	date := domain.HumanDate(expiresAt)

	if !now.Before(expiresAt) {
		return "expired on " + date
	}

	days := int(expiresAt.Sub(now).Hours() / 24)
	if days < 1 {
		return fmt.Sprintf("expires on %s (within a day)", date)
	}

	return fmt.Sprintf("expires on %s (in %s)", date, domain.Count(days, "day", "days"))
}

// IsUnauthorized reports whether err represents GitHub rejecting the
// request's credentials specifically (HTTP 401) — as opposed to a
// network failure, rate limiting, or any other error shape.
func IsUnauthorized(err error) bool {

	var ghErr *github.ErrorResponse

	if errors.As(err, &ghErr) {
		return ghErr.Response != nil && ghErr.Response.StatusCode == 401
	}

	return false
}

// Diagnose turns an authentication-related API error into a message
// that explains what's actually wrong, incorporating expiry
// information when GitHub provided it. ok is false when err isn't an
// authentication problem at all (network error, rate limiting, etc.) —
// callers should fall back to showing err directly in that case, since
// this has nothing more useful to add.
func Diagnose(err error, resp *github.Response) (message string, ok bool) {

	if err == nil || !IsUnauthorized(err) {
		return "", false
	}

	status, expiresAt := CheckExpiration(resp)

	if status == Expired {
		return fmt.Sprintf(
			"GitHub rejected the token: it expired on %s. Generate a new token and run `gitback init --force` (or `gitback init --use-env-token`).",
			domain.HumanDate(expiresAt),
		), true
	}

	return "GitHub rejected the token (invalid, revoked, or insufficient permissions). " +
		"Verify the token and its permissions, or generate a new one and run `gitback init --force`.", true
}

// Login asks GitHub who the token belongs to and returns that account's
// login name. It is how `gitback init` proves a token works before
// anything is saved.
//
// On an authentication failure the returned error already carries the
// explanation from Diagnose (expired, revoked, ...), so callers can show it
// as it is. Any other failure (network, rate limit) is wrapped unchanged.
func Login(ctx context.Context, token string) (string, error) {

	client, err := NewClient(token)
	if err != nil {
		return "", err
	}

	user, resp, err := client.Users.Get(ctx, "")
	if err != nil {
		if msg, ok := Diagnose(err, resp); ok {
			return "", fmt.Errorf("github authentication failed: %s", msg)
		}
		return "", fmt.Errorf("github authentication failed: %w", err)
	}

	return user.GetLogin(), nil
}

// NewClient returns a GitHub API client that authenticates with token. It is
// the only place GitBack builds one, so anything every request needs
// (authentication today; timeouts or a User-Agent later) is set here.
func NewClient(token string) (*github.Client, error) {
	return github.NewClient(github.WithAuthToken(token))
}
