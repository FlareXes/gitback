// Package ghauth is everything GitBack knows about talking to GitHub as an
// authenticated user: building the API client, checking that a token works,
// reading the expiry date GitHub attaches to fine-grained tokens, and
// turning an authentication failure into a message that says what to do.
//
// It is the one place a GitHub client is created (NewClient), so anything
// every request needs is set once.
package ghauth
