package mirror

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/tools"
)

// formatRules are the `git fsck` rules about how a commit, tree, tag or
// .gitmodules file is written. An object that breaks one is not damaged: git
// checks an object's hash first, so it is exactly what upstream has, and a
// fresh clone would bring the same object back.
//
// It is a fixed list because git's own list also holds rules that do mean
// damage to the mirror: badRefContent and others about ref files, and
// gitmodulesMissing and gitattributesMissing for a blob that cannot be read.
// A rule that is not listed here still fails the check, so a rule that a later
// git adds is treated as damage until someone has looked at it.
//
// nulInHeader and unterminatedHeader would belong here, but git does not
// allow them to be changed. Rules that are only warnings need no entry.
//
// They are described under "FSCK MESSAGES" in `git help fsck`.
var formatRules = []string{
	"badDate", "badDateOverflow", "badEmail", "badGpgsig",
	"badHeaderContinuation", "badName", "badObjectSha1", "badParentSha1",
	"badTimezone", "badTree", "badTreeSha1", "badType", "duplicateEntries",
	"gitattributesBlob", "gitattributesLarge", "gitattributesLineLength",
	"gitmodulesBlob", "gitmodulesLarge", "gitmodulesName", "gitmodulesPath",
	"gitmodulesSymlink", "gitmodulesUpdate", "gitmodulesUrl",
	"missingAuthor", "missingCommitter", "missingEmail",
	"missingNameBeforeEmail", "missingObject", "missingSpaceBeforeDate",
	"missingSpaceBeforeEmail", "missingTag", "missingTagEntry",
	"missingTree", "missingType", "missingTypeEntry", "multipleAuthors",
	"treeNotSorted", "zeroPaddedDate",
}

// formatRuleArgs returns the git options that turn formatRules into warnings,
// so that they no longer fail `git fsck`. configHelp is what `git help -c`
// printed, one setting per line. A rule that it does not name is left out,
// because git fsck dies on a rule it does not know.
func formatRuleArgs(configHelp string) []string {

	supported := strings.Fields(configHelp)

	var args []string
	for _, rule := range formatRules {
		if setting := "fsck." + rule; slices.Contains(supported, setting) {
			args = append(args, "-c", setting+"=warn")
		}
	}

	return args
}

// fsckRuleArgs is formatRuleArgs for the installed git, which is asked once
// per engine. If git cannot say what it supports, the result is empty: every
// rule then fails the check, and a warning in the log says so.
func (e *Engine) fsckRuleArgs(ctx context.Context) []string {

	e.fsckRulesOnce.Do(func() {

		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		cmd := exec.CommandContext(ctx, tools.Path("git"), "help", "-c")
		cmd.Env = e.isolatedGitEnv()
		cmd.WaitDelay = gitWaitDelay

		output, err := cmd.Output()
		if err == nil {
			e.fsckRules = formatRuleArgs(string(output))
		}

		if len(e.fsckRules) == 0 {
			e.logger.Emit(logging.Events.Mirror.FsckRulesUnavailable, logging.WithError(err))
		}
	})

	return e.fsckRules
}
