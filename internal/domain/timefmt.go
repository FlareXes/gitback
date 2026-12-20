package domain

import "time"

// GitBack formats times in exactly three ways, all defined here so no call
// site invents its own. The rule is:
//
//   - Inside the program and in file names, UTC.
//   - Anything a person or a log-collecting system reads (stdout, mirrors.json,
//     log entries, `gitback health`): local time with a numeric offset,
//     which a SIEM can parse and convert.

// Wall formats t in RFC 3339 with a numeric UTC offset, for example
// "2026-09-28T11:26:16+05:30". It uses t's own zone and does no conversion, so
// callers pass time.Now(), which is local, to get local time. It is used for
// structured log entries, mirrors.json and the `health` report. The offset
// is what lets a reader convert it, so a time is never ambiguous.
func Wall(t time.Time) string {
	return t.Format(time.RFC3339)
}

// fileStampLayout is a UTC timestamp that is safe in a file name and sorts
// in chronological order when sorted as text.
const fileStampLayout = "2006-01-02T15-04-05Z"

// FileStamp formats t for use in a file name, for example
// "2026-09-28T05-56-16Z". It is always UTC, whatever location t has.
//
// UTC is deliberate. Snapshot retention relies on "alphabetical order is
// chronological order", and local time can step backward at the end of
// daylight saving time, which would silently break that. UTC has no such
// step. Quarantine copies use the same stamp as a suffix.
func FileStamp(t time.Time) string {
	return t.UTC().Format(fileStampLayout)
}

// ParseFileStamp is the inverse of FileStamp: it reads the UTC time out of a
// stamp such as "2026-09-28T05-56-16Z". Keeping both directions here means
// the layout is written down once.
func ParseFileStamp(stamp string) (time.Time, error) {
	return time.ParseInLocation(fileStampLayout, stamp, time.UTC)
}

// humanDateLayout is how GitBack shows a date to a person.
const humanDateLayout = "Mon, Jan 2 2006"

// HumanDate formats t as a date for a person to read, for example
// "Mon, Oct 12 2026". It is used for token expiry dates.
func HumanDate(t time.Time) string {
	return t.Format(humanDateLayout)
}
