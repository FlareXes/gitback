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
// response when the token in use has an expiration set. Fine-grained personal
// access tokens carry it, and only when an expiration was actually chosen: a
// classic token, or a fine-grained one set to never expire, never has it. So
// a response without the header says nothing about whether the token is
// fine.
const ExpirationHeader = "github-authentication-token-expiration"

// WarnWindow is how far ahead of the expiry date gitback starts warning (in
// discovery, in doctor, and in the log). Two weeks leaves time to make a new
// token and run `gitback init --force` before a scheduled run hits the wall.
const WarnWindow = 14 * 24 * time.Hour // 14 days

// expirationLayout is the format of the header's value, such as
// "2026-10-15 00:00:00 UTC". GitHub writes the time zone as UTC, which Go's
// "MST" element reads as UTC.
const expirationLayout = "2006-01-02 15:04:05 MST"

// ParseExpiration reads the expiry time out of resp's ExpirationHeader. ok is
// false when there is nothing usable: no response (a network failure that
// never reached GitHub), no header, or a value that does not fit the layout.
// Callers must read ok=false as "no information", never as "the token is
// fine", because most tokens simply never carry the header.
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

// ExpiryStatus is how urgent a token's expiry is. The zero value, NoExpiryInfo,
// is the safe default for a response that said nothing.
type ExpiryStatus int

const (
	// NoExpiryInfo means ParseExpiration found nothing to report.
	NoExpiryInfo ExpiryStatus = iota

	// ExpiryOK means the token expires, but further away than WarnWindow.
	ExpiryOK

	// ExpiringSoon means it expires within WarnWindow.
	ExpiringSoon

	// Expired means the expiry time has passed.
	Expired
)

// CheckExpiration says how close resp's token is to expiring, and when. With
// no expiry information it returns NoExpiryInfo and the zero time. It compares
// against the current time, so the same response can move from ExpiryOK to
// ExpiringSoon between calls.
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
// "expired on Fri, Jan 2 2026", "expires on Fri, Jan 9 2026 (in 3 days)" or
// "expires on Fri, Jan 9 2026 (within a day)". The days are whole days left,
// rounded down, and a token that has already expired is never described with
// a negative number. now is a parameter so the wording can be tested at a
// fixed time.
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

// IsUnauthorized reports whether err is GitHub rejecting the request's
// credentials, which is HTTP 401. A network failure, a rate limit and a 403
// (the token is valid but not allowed to do that) are all false, because
// each needs different advice.
func IsUnauthorized(err error) bool {

	var ghErr *github.ErrorResponse

	if errors.As(err, &ghErr) {
		return ghErr.Response != nil && ghErr.Response.StatusCode == 401
	}

	return false
}

// Diagnose turns a rejected-token error into a message that says what to do.
// ok is false when err is not an authentication failure (see IsUnauthorized),
// and then the caller shows err as it is: Diagnose has nothing to add to a
// network error or a rate limit.
//
// A 401 has two explanations GitBack can tell apart. When the expiry header
// shows the token has expired, the message says so, with the date. Otherwise
// all it can say is that the token is invalid, revoked or lacks permission,
// since GitHub answers all three the same way. resp may be nil.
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

// Login asks GitHub who the token belongs to and returns that account's login
// name. It is how `gitback init` proves a token works before anything is
// saved.
//
// On an authentication failure the returned error already holds Diagnose's
// explanation, so callers can show it as it is. Any other failure (network,
// rate limit) is wrapped with %w, so errors.Is and errors.As still see the
// cause. There is no timeout of its own: ctx sets the limit.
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

// NewClient returns a GitHub API client that sends token with every request.
// It is the only place GitBack builds one, so whatever every request needs is
// set here. It makes no request itself, and an invalid token is not noticed
// until the first call.
//
// Callers put their own deadline on each call through the context; the client
// has no timeout of its own.
func NewClient(token string) (*github.Client, error) {
	return github.NewClient(github.WithAuthToken(token))
}
