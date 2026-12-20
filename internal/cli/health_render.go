package cli

import (
	"fmt"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/health"
)

// This file turns a health.HealthReport into the rail `gitback health`
// prints. It lives in the CLI layer on purpose: the health package computes
// the report and returns data; only the layer that owns the terminal decides
// how to display it. `--json` bypasses all of this.

// maxListedOrphans caps how many names are printed per group in the
// human report. If a token loses access, thousands of mirrors can be
// orphaned at once; the full list is always available via --json.
const maxListedOrphans = 10

// printHealthReport draws the whole human report for `gitback health`: the
// Freshness, Mirrors, Snapshots and Storage sections, an Attention section
// when there is something to act on, and the closing line. The closing
// line's word follows report.Status:
//
//   - healthy: OK.
//   - critical: CRITICAL.
//   - anything else: WARNING.
//
// For the last two the issue count is the number of warnings, and the exit
// status shown is the one the process will end with (see healthExit). The
// caller owns the header; this function only prints from the first section
// on.
func printHealthReport(r *rail, report *health.HealthReport) {

	printFreshness(r, report)
	printMirrors(r, report)
	printSnapshots(r, report)
	printStorage(r, report)
	printAttention(r, report)

	switch report.Status {
	case "healthy":
		r.Close(levelOK, "OK", "healthy", nil)
	case "critical":
		r.Close(levelBad, "CRITICAL", domain.Count(len(report.Warnings), "issue", "issues"), healthExit(report))
	default:
		r.Close(levelWarn, "WARNING", domain.Count(len(report.Warnings), "issue", "issues"), healthExit(report))
	}
}

// healthExit is the error a report that is not healthy turns into. It is a
// *domain.PartialError so the command exits 2, the same code a partial sync
// uses: scripts can treat "ran but needs attention" the same way for both.
// Passing it to Close is also what makes the closing line show "exit 2".
// A healthy report passes nil instead and exits 0.
func healthExit(report *health.HealthReport) error {
	return &domain.PartialError{Summary: "health status is " + report.Status}
}

// printFreshness draws the Freshness section: when the last sync and the last
// complete snapshot happened, the limit each is held to
// (health.max_sync_age_hours and health.max_snapshot_age_hours) and whether
// it passed. The section is "stale" if either is, and a stale value
// is what pushes the report to a warning. Limits of 0 mean "no limit", and
// are shown that way.
func printFreshness(r *rail, report *health.HealthReport) {

	stale := report.Sync.Stale || report.Snapshots.Stale

	if stale {
		r.Section("Freshness", levelWarn, "stale")
	} else {
		r.Section("Freshness", levelOK, "ok")
	}

	r.Row("Last sync", freshnessValue(r, syncAge(report), report.Sync.LimitHours, report.Sync.Stale))
	r.Row("Last snapshot", freshnessValue(r, snapshotAge(report), report.Snapshots.LimitHours, report.Snapshots.Stale))

	r.EndSection()
}

// age is how long ago something happened, or why that is not known. text is
// always ready to print; known tells freshnessValue whether it is a real age,
// because only then can the row say "ok" (a limit cannot be judged against
// "never recorded").
type age struct {
	text  string
	known bool
}

// syncAge describes how long ago the last sync completed, from the age the
// health report already worked out; it does no clock arithmetic of its own.
// With no completion time on record it says "never recorded", and with a
// recorded time that does not parse as a timestamp it says "unreadable".
// Neither case is a known age.
func syncAge(report *health.HealthReport) age {

	switch {
	case report.Sync.CompletedAt == "":
		return age{text: "never recorded"}
	case report.Sync.AgeSeconds == nil:
		return age{text: "unreadable"}
	}

	return age{text: ago(time.Duration(*report.Sync.AgeSeconds) * time.Second), known: true}
}

// snapshotAge describes how long ago the latest complete snapshot was made,
// the same way syncAge does for syncs. The cases, in order: no snapshots at
// all ("none yet"); snapshots exist but none is complete ("only partial
// ones"); a complete one whose file name carries no readable time stamp (a
// *.tar.zst put there by hand), where the file name is shown instead;
// otherwise the age. Partial snapshots are never counted, because only a
// finished one can be restored.
func snapshotAge(report *health.HealthReport) age {

	switch {
	case report.Snapshots.Count == 0:
		return age{text: "none yet"}
	case report.Snapshots.LatestComplete == "":
		return age{text: "only partial ones"}
	case report.Snapshots.AgeSeconds == nil:
		return age{text: report.Snapshots.LatestComplete}
	}

	return age{text: ago(time.Duration(*report.Snapshots.AgeSeconds) * time.Second), known: true}
}

// freshnessValue builds the value column of one freshness row, laid out as
// three aligned parts: the age text, the limit ("limit 24h" or "no limit"),
// and a state mark. The mark is "stale" when the report said so, "ok" when
// there is a limit and the age is a real one that met it, and empty
// otherwise, so a row without a limit is never marked as passing.
func freshnessValue(r *rail, a age, limitHours int, stale bool) string {

	limit := "no limit"
	if limitHours > 0 {
		limit = fmt.Sprintf("limit %dh", limitHours)
	}

	state := ""
	switch {
	case stale:
		state = r.Mark(levelWarn, "stale")
	case limitHours > 0 && a.known:
		state = r.Mark(levelOK, "ok")
	}

	return fmt.Sprintf("%-16s %s  %s", a.text, r.Dim(fmt.Sprintf("%-10s", limit)), state)
}

// ago writes a duration the way a person would say it, keeping two units so
// the number stays meaningful at each scale: "just now" under a minute,
// "12m ago", "2h 14m ago" up to 48 hours, then "3d 2h ago". A negative
// duration (a recorded time in the future, after the clock moved back) is
// treated as zero, so it reads "just now" instead of a negative age.
func ago(d time.Duration) string {

	if d < 0 {
		d = 0
	}

	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %dm ago", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd %dh ago", int(d.Hours())/24, int(d.Hours())%24)
	}
}

// printMirrors draws the Mirrors section: one row per kind with its healthy,
// failed and (when there are any) interrupted counts, a Quarantine row when
// anything is quarantined, and the orphan lists. The section turns to
// "attention" when any mirror has failed or sits in quarantine. The Gists row
// is left out when the account has no gists, so a repositories-only setup
// does not show an empty line.
func printMirrors(r *rail, report *health.HealthReport) {

	failed := report.Repositories.Failed + report.Gists.Failed
	quarantined := report.Quarantine.Repositories + report.Quarantine.Gists

	if failed > 0 || quarantined > 0 {
		r.Section("Mirrors", levelWarn, "attention")
	} else {
		r.Section("Mirrors", levelOK, "ok")
	}

	r.Row("Repositories", kindSummary(report.Repositories))

	if report.Gists.Total > 0 {
		r.Row("Gists", kindSummary(report.Gists))
	}

	if quarantined > 0 {
		r.Row("Quarantine", fmt.Sprintf(
			"%s · %s",
			domain.Count(report.Quarantine.Repositories, "repository", "repositories"),
			domain.Count(report.Quarantine.Gists, "gist", "gists"),
		))
	}

	printOrphans(r, "no longer updated", report.Orphaned.Mirrors)
	printOrphans(r, "quarantined, cannot recover", report.Orphaned.Quarantine)

	r.EndSection()
}

// kindSummary is the text of a Repositories or Gists row, such as
// "41 healthy · 2 failed". Interrupted mirrors are mentioned only when there
// are some, because for most runs the count is zero and the word would be
// noise.
func kindSummary(k health.KindHealth) string {

	s := fmt.Sprintf("%d healthy · %d failed", k.Healthy, k.Failed)

	if k.Interrupted > 0 {
		s += fmt.Sprintf(" · %d interrupted", k.Interrupted)
	}

	return s
}

// printOrphans lists mirrors that are on disk but not in the inventory,
// capped so a lost token cannot print thousands of lines.
func printOrphans(r *rail, why string, list health.OrphanList) {

	if list.Count() == 0 {
		return
	}

	r.Row("Not in inventory", fmt.Sprintf("%d %s", list.Count(), r.Dim("("+why+")")))

	names := append(append([]string{}, list.Repositories...), list.Gists...)

	shown := names
	if len(shown) > maxListedOrphans {
		shown = names[:maxListedOrphans]
	}

	for _, name := range shown {
		r.Text("  " + r.Dim(name))
	}

	if omitted := len(names) - len(shown); omitted > 0 {
		r.Text("  " + r.Dim(fmt.Sprintf("… and %d more (see `gitback health --json`)", omitted)))
	}
}

// printSnapshots draws the Snapshots section: how many are kept, their
// combined size, and the name of the latest one, or "none yet". It is always
// "ok" on its own: a missing or old snapshot is judged in Freshness, which
// knows the configured limit.
func printSnapshots(r *rail, report *health.HealthReport) {

	r.Section("Snapshots", levelOK, "ok")

	if report.Snapshots.Count == 0 {
		r.Text("none yet")
	} else {
		r.Row("Kept", fmt.Sprintf("%d · %s", report.Snapshots.Count, domain.FormatBytes(int64(report.Snapshots.Size))))
		r.Row("Latest", report.Snapshots.Latest)
	}

	r.EndSection()
}

// printStorage draws the Storage section: for each filesystem the report
// checked, its path and how much space is free in bytes and percent. The
// mirror and snapshot directories are listed separately only when they are
// on different filesystems, because the report counts each filesystem once.
// The section is "low", drawn in the bad colour, if any disk is under
// health.minimum_free_disk_percent.
func printStorage(r *rail, report *health.HealthReport) {

	low := false
	for _, disk := range report.Disks {
		low = low || disk.Low
	}

	if low {
		r.Section("Storage", levelBad, "low")
	} else {
		r.Section("Storage", levelOK, "ok")
	}

	for _, disk := range report.Disks {
		r.Text(disk.Path)
		r.Row("  Free", fmt.Sprintf(
			"%s of %s (%d%%)",
			domain.FormatBytes(int64(disk.Free)),
			domain.FormatBytes(int64(disk.Total)),
			disk.FreePercent,
		))
	}

	r.EndSection()
}

// printAttention lists what is wrong and what to do about it, when anything is.
func printAttention(r *rail, report *health.HealthReport) {

	if len(report.Warnings) == 0 && len(report.Recommendations) == 0 {
		return
	}

	r.Section("Attention", levelPlain, "")

	for _, warning := range report.Warnings {
		r.Text(r.Mark(levelWarn, "!") + " " + warning)
	}

	for _, recommendation := range report.Recommendations {
		r.Text(r.Dim("fix") + "  " + recommendation)
	}

	r.EndSection()
}
