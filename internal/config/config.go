package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
	"github.com/spf13/viper"
)

// Config is every setting a person can change, one struct per [table] in
// config.toml. The mapstructure tags are the key names in the file, and the
// names in docs and error messages (such as sync.workers) are the table and
// the key. A new setting needs its field here, a default in Default, a check
// in Validate and an entry in the template and the example. The tests keep
// the template and the example in step with this struct and with Default.
type Config struct {
	GitHub   GitHubConfig
	Storage  StorageConfig
	Sync     SyncConfig
	Snapshot SnapshotConfig
	Health   HealthConfig
	Logging  LoggingConfig
}

// GitHubConfig is the [github] table: what discovery asks GitHub for.
type GitHubConfig struct {
	// BackupGists adds the token user's gists to what is discovered and
	// synced. Turning it off later does not delete gist mirrors already on
	// disk; they are left as they are and health points them out.
	BackupGists bool `mapstructure:"backup_gists"`

	// Affiliation says which repositories discovery lists: the ones the
	// token's user owns, ones they collaborate on, and/or ones they can
	// reach as an organization member. Values are GitHub's own words for
	// the `affiliation` parameter of "list repositories for the
	// authenticated user"; see ValidAffiliations.
	Affiliation []string `mapstructure:"affiliation"`
}

// ValidAffiliations are the values GitHub accepts for `affiliation`.
var ValidAffiliations = []string{"owner", "collaborator", "organization_member"}

// StorageConfig is the [storage] table.
type StorageConfig struct {
	// MirrorRoot is the directory that holds the mirrors. Changing it does not
	// move existing mirrors. See Mirrors for what GitBack puts under it.
	MirrorRoot string `mapstructure:"mirror_root"`
}

// SnapshotConfig is the [snapshot] table.
type SnapshotConfig struct {
	// OutputDirectory is where snapshot archives are written. It must not be
	// the mirror root or inside it, or the other way round (see relationIssue),
	// because retention deletes files here.
	OutputDirectory string `mapstructure:"output_directory"`

	// KeepLast is how many of the newest snapshots survive; older ones are
	// deleted after each successful snapshot. 0 keeps every snapshot.
	KeepLast int `mapstructure:"keep_last"`
}

// SyncConfig is the [sync] table: how mirrors are fetched.
type SyncConfig struct {
	// Workers is how many mirrors are cloned or updated at once, and
	// RetryAttempts how many times one failed git operation is tried in all.
	// Both are at least 1.
	Workers       int `mapstructure:"workers"`
	RetryAttempts int `mapstructure:"retry_attempts"`

	// GitTimeoutMinutes caps how long one git command (a clone, an update or
	// an integrity check) may run. Zero, the default, means no limit: a
	// repository as large as the Linux kernel can legitimately take hours.
	// A connection that stops moving data is stopped separately, whatever
	// this is set to.
	GitTimeoutMinutes int `mapstructure:"git_timeout_minutes"`

	// FsckIntervalDays is how long a passed `git fsck` stays valid. Zero, the
	// default, checks every mirror on every sync. A positive value checks a
	// mirror only when its last passed check is older than that, which
	// saves a full read of every repository on every run.
	FsckIntervalDays int `mapstructure:"fsck_interval_days"`

	// Prune makes a mirror follow upstream deletions: a branch or tag deleted
	// on GitHub is deleted from the mirror too. Off by default, because a
	// backup that silently loses what you deleted (or what an attacker
	// deleted) is not much of a backup.
	Prune bool `mapstructure:"prune"`
}

// HealthConfig is the [health] table: the limits `gitback health` judges
// against.
type HealthConfig struct {
	// MinimumFreeDiskPercent is the least free space, as a percent of the
	// filesystem, that health accepts on a disk GitBack writes to. Under it
	// the report is critical. The free percentage is rounded down before
	// the comparison. 0 never triggers.
	MinimumFreeDiskPercent int `mapstructure:"minimum_free_disk_percent"`

	// MaxSyncAgeHours is how long ago the last sync may have finished before
	// `gitback health` warns. 0 turns the check off.
	MaxSyncAgeHours int `mapstructure:"max_sync_age_hours"`

	// MaxSnapshotAgeHours is the same for the newest complete snapshot. They
	// are separate settings because syncing and snapshotting often run on
	// different schedules. 0 turns the check off.
	MaxSnapshotAgeHours int `mapstructure:"max_snapshot_age_hours"`
}

// LoggingConfig is the [logging] table: how long log files are kept. Both
// settings are used when the log opens (see logging.New).
type LoggingConfig struct {
	// DeleteAfterDays deletes log files older than this many days. 0 keeps
	// every log file forever.
	DeleteAfterDays int `mapstructure:"delete_after_days"`

	// KeepNewestFiles is a floor: the N most recent log files are never
	// deleted, however old, so a rare schedule does not wipe its own history.
	KeepNewestFiles int `mapstructure:"keep_newest_files"`
}

// Mirrors returns the mirror tree under the configured MirrorRoot. The
// directories for repositories, gists and quarantine inside it are fixed
// conventions derived from the root, not separate settings, and
// store.MirrorTree is where they are defined. Use it, and not string
// joins on MirrorRoot, so paths are built in one place.
func (c Config) Mirrors() store.MirrorTree {
	return store.MirrorTree{Root: c.Storage.MirrorRoot}
}

// Default returns the settings GitBack uses for anything the config file does
// not set. It takes the resolved Paths because the default mirror and
// snapshot directories sit under the data directory.
//
// It is used in three places: Load starts from it and lets the file override
// it; `gitback init` writes it into a new file; and the template shows it in
// each setting's comment. Changing a value here therefore changes what an
// existing file gets for a setting it omits, but not what a file that already
// lists the setting says, and the template test checks the comments follow.
func Default(paths store.Paths) Config {
	return Config{
		GitHub: GitHubConfig{BackupGists: true, Affiliation: []string{"owner"}},
		Storage: StorageConfig{
			MirrorRoot: filepath.Join(paths.DataDir, "mirrors"),
		},
		Snapshot: SnapshotConfig{
			OutputDirectory: filepath.Join(paths.DataDir, "snapshots"),
			KeepLast:        0,
		},
		Sync: SyncConfig{
			Workers:          3,
			RetryAttempts:    3,
			FsckIntervalDays: 0,

			GitTimeoutMinutes: 0,

			Prune: false,
		},
		Health: HealthConfig{
			MinimumFreeDiskPercent: 20,
			MaxSyncAgeHours:        48,
			MaxSnapshotAgeHours:    48,
		},
		Logging: LoggingConfig{
			DeleteAfterDays: 30,
			KeepNewestFiles: 10,
		},
	}
}

// tomlStrings writes list as a TOML array of strings: ["a", "b"]. The
// template uses it for the affiliation list. Go's %q quoting is the same as
// TOML's for the plain words these lists hold.
func tomlStrings(list []string) string {
	quoted := make([]string, len(list))
	for i, s := range list {
		quoted[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// Load reads config.toml, checks it and returns the settings to run with.
//
//  1. A missing file is an error that says to run `gitback init`. There is no
//     fallback to defaults for a missing file, because an unattended backup
//     must not run on settings nobody chose.
//  2. The settings start from Default, and ReadConfig lays the file over
//     them, so a setting the file leaves out keeps its default. A key the file
//     has that GitBack does not know is an error.
//  3. The two directories are cleaned (see cleanPath) and Validate runs.
//     Every problem it finds is reported in one error.
//
// Load only reads: it does not create the directories it names.
func Load(paths store.Paths) (*Config, error) {

	if _, err := os.Stat(paths.ConfigFile); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf(
				"config file not found at %s; run `gitback init`",
				paths.ConfigFile,
			)
		}
		return nil, err
	}

	cfg := Default(paths)

	if err := ReadConfig(paths, &cfg); err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	// Cleaned before validating so "/data/mirrors/" and "/data/./mirrors" are
	// the same path in every comparison and every message after this.
	cfg.Storage.MirrorRoot = cleanPath(cfg.Storage.MirrorRoot)
	cfg.Snapshot.OutputDirectory = cleanPath(cfg.Snapshot.OutputDirectory)

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// cleanPath tidies a configured path. An empty value stays empty, because
// filepath.Clean("") is "." and would hide a missing setting from Validate.
func cleanPath(path string) string {

	if path == "" {
		return path
	}

	return filepath.Clean(path)
}

// ReadConfig lays the settings in the config file over cfg. Keys the file
// does not mention are left as they were in cfg, which is how Load applies
// defaults. It does not validate; Load does that.
//
// Nothing else is read. The only environment variables GitBack uses are
// GITBACK_HOME and GITBACK_TOKEN, plus the standard XDG ones that say where
// files live, so no setting can come from the environment: what is in
// config.toml is what runs.
func ReadConfig(paths store.Paths, cfg *Config) error {
	v := viper.New()
	v.SetConfigFile(paths.ConfigFile)

	if err := v.ReadInConfig(); err != nil {
		return err
	}

	// UnmarshalExact makes an unknown key an error and not something to skip.
	// A typo such as `retry_atempts`, or `prune = true` under the wrong table,
	// would otherwise leave the default in force while the file reads as if
	// the setting were on, and a backup tool must not fail quietly like that.
	if err := v.UnmarshalExact(cfg, viper.DecodeHook(checkType)); err != nil {
		return fmt.Errorf(
			"%s has settings GitBack does not recognise, or values of the wrong type; check spelling and which [table] each setting is under: %w",
			paths.ConfigFile, err,
		)
	}

	return nil
}

// checkType refuses a value that is not written in the type its setting has.
// Without it the library converts: `keep_last = true` becomes 1 and 2.9
// becomes 2, and retention then deletes snapshots nobody asked it to.
func checkType(from, to reflect.Kind, value any) (any, error) {

	switch {
	case to == reflect.Int && from != reflect.Int64: // TOML's whole numbers
		return nil, fmt.Errorf("must be a whole number without quotes, not %#v", value)
	case to == reflect.Bool && from != reflect.Bool:
		return nil, fmt.Errorf("must be true or false without quotes, not %#v", value)
	case to == reflect.String && from != reflect.String:
		return nil, fmt.Errorf("must be text in quotes, not %#v", value)
	case to == reflect.Slice && from != reflect.Slice:
		return nil, fmt.Errorf("must be a list in square brackets, not %#v", value)
	}

	return value, nil
}

// ReadToken returns the GitHub token and logs which source it came from, as
// "env" or "file" and never the token itself.
//
// GITBACK_TOKEN wins when it is set and not blank, and then the token file is
// not read at all. Otherwise the token file is used. Whitespace around the
// value is trimmed in both cases, which covers the newline a text editor adds.
// A missing or empty file is the "token not configured" error, which names
// both ways to fix it; a file that exists but cannot be read is a different
// error that carries the cause.
//
// The token is not part of Config: whoever needs it calls ReadToken, so the
// file is never parsed into settings. logger may be nil (doctor can run
// before a log exists), and Emit accepts that.
func ReadToken(paths store.Paths, logger *logging.Logger) (string, error) {

	if token := strings.TrimSpace(os.Getenv("GITBACK_TOKEN")); token != "" {

		logger.Emit(
			logging.Events.Config.TokenSourceResolved,
			logging.WithDetails(map[string]any{"source": "env"}),
		)

		return token, nil
	}

	data, err := os.ReadFile(paths.TokenFile)

	// Built before the read because two different failures return it: no file
	// and an empty file.
	errTokenNotConfigured := fmt.Errorf(
		"github token not configured; either:\n" +
			"  • set GITBACK_TOKEN\n" +
			"  • run: gitback init",
	)

	if err != nil {

		if os.IsNotExist(err) {
			return "", errTokenNotConfigured
		}

		return "", fmt.Errorf("read token file: %w", err)
	}

	token := strings.TrimSpace(string(data))

	if token == "" {
		return "", errTokenNotConfigured
	}

	logger.Emit(
		logging.Events.Config.TokenSourceResolved,
		logging.WithDetails(map[string]any{"source": "file"}),
	)

	return token, nil
}
