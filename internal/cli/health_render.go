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

// printHealthReport draws the report and its closing line.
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

// healthExit is the error a non-healthy report turns into, so the closing
// line shows the exit status the process will end with.
func healthExit(report *health.HealthReport) error {
	return &domain.PartialError{Summary: "health status is " + report.Status}
}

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

// age is how long ago something happened, or why that is not known.
type age struct {
	text  string
	known bool
}

// syncAge and snapshotAge describe how long ago something happened, from the
// ages the health report already worked out.
func syncAge(report *health.HealthReport) age {

	switch {
	case report.Sync.CompletedAt == "":
		return age{text: "never recorded"}
	case report.Sync.AgeSeconds == nil:
		return age{text: "unreadable"}
	}

	return age{text: ago(time.Duration(*report.Sync.AgeSeconds) * time.Second), known: true}
}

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

// freshnessValue is the value column of a freshness row: the age, the limit
// it is held to, and whether it passed.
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

// ago writes an age the way a person would say it: "2h 14m ago",
// "3d 2h ago".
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
