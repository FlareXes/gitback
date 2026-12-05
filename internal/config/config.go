package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
	"github.com/spf13/viper"
)

type Config struct {
	GitHub   GitHubConfig
	Storage  StorageConfig
	Sync     SyncConfig
	Snapshot SnapshotConfig
	Health   HealthConfig
	Logging  LoggingConfig
}

type GitHubConfig struct {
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

type StorageConfig struct {
	MirrorRoot string `mapstructure:"mirror_root"`
}

type SnapshotConfig struct {
	OutputDirectory string `mapstructure:"output_directory"`

	// KeepLast is how many of the newest snapshots survive; older ones are
	// deleted after each successful snapshot. 0 keeps every snapshot.
	KeepLast int `mapstructure:"keep_last"`
}

type SyncConfig struct {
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

type HealthConfig struct {
	MinimumFreeDiskPercent uint8 `mapstructure:"minimum_free_disk_percent"`

	// MaxSyncAgeHours is how long ago the last sync may have finished before
	// `gitback health` warns. 0 turns the check off.
	MaxSyncAgeHours int `mapstructure:"max_sync_age_hours"`

	// MaxSnapshotAgeHours is the same for the newest complete snapshot. They
	// are separate settings because syncing and snapshotting often run on
	// different schedules. 0 turns the check off.
	MaxSnapshotAgeHours int `mapstructure:"max_snapshot_age_hours"`
}

type LoggingConfig struct {
	// DeleteAfterDays deletes log files older than this many days. 0 keeps
	// every log file forever.
	DeleteAfterDays int `mapstructure:"delete_after_days"`

	// KeepNewestFiles is a floor: the N most recent log files are never
	// deleted, however old, so a rare schedule does not wipe its own history.
	KeepNewestFiles int `mapstructure:"keep_newest_files"`
}

// Mirrors is the mirror tree under the user-configured MirrorRoot. The
// per-kind and quarantine directories are fixed GitBack conventions derived
// from it, not separate settings; store.MirrorTree defines them.
func (c Config) Mirrors() store.MirrorTree {
	return store.MirrorTree{Root: c.Storage.MirrorRoot}
}

// Default returns the default configuration, given a resolved Paths so
// that default mirror/snapshot paths sit alongside GitBack's other data.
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

// Write writes the GitBack configuration file.
func Write(path string, cfg Config) error {
	content := fmt.Sprintf(`# GitBack configuration

[github]
backup_gists = %t
affiliation = %s

[storage]
mirror_root = %q

[snapshot]
output_directory = %q
keep_last = %d

[sync]
workers = %d
retry_attempts = %d
git_timeout_minutes = %d
fsck_interval_days = %d
prune = %t

[health]
minimum_free_disk_percent = %d
max_sync_age_hours = %d
max_snapshot_age_hours = %d

[logging]
delete_after_days = %d
keep_newest_files = %d
`,
		cfg.GitHub.BackupGists,
		tomlStrings(cfg.GitHub.Affiliation),
		cfg.Storage.MirrorRoot,
		cfg.Snapshot.OutputDirectory,
		cfg.Snapshot.KeepLast,
		cfg.Sync.Workers,
		cfg.Sync.RetryAttempts,
		cfg.Sync.GitTimeoutMinutes,
		cfg.Sync.FsckIntervalDays,
		cfg.Sync.Prune,
		cfg.Health.MinimumFreeDiskPercent,
		cfg.Health.MaxSyncAgeHours,
		cfg.Health.MaxSnapshotAgeHours,
		cfg.Logging.DeleteAfterDays,
		cfg.Logging.KeepNewestFiles,
	)

	return os.WriteFile(path, []byte(content), 0600)
}

// tomlStrings writes list as a TOML array of strings: ["a", "b"].
func tomlStrings(list []string) string {
	quoted := make([]string, len(list))
	for i, s := range list {
		quoted[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// Load reads and validates configuration using the given Paths to locate
// config.toml. It never falls back to defaults — a missing config file is
// a hard error, since GitBack shouldn't silently run on unconfigured
// defaults. Run `gitback init` to create one.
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

	// Normalise before validating so "/data/mirrors/" and
	// "/data/./mirrors" are the same path everywhere downstream.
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

func ReadConfig(paths store.Paths, cfg *Config) error {
	v := viper.New()
	v.SetConfigFile(paths.ConfigFile)
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		return err
	}

	// A setting an earlier GitBack accepted under another name gets its own
	// message, ahead of the generic one, so the fix is obvious.
	if err := renamedSettingsError(paths.ConfigFile, v.IsSet); err != nil {
		return err
	}

	// Exact: a key GitBack does not know is an error, not something to skip.
	// A typo such as `retry_atempts` or `prune = true` under the wrong table
	// would otherwise leave the default in force while the file reads as if
	// the setting were on, which for a backup tool fails silently.
	if err := v.UnmarshalExact(cfg); err != nil {
		return fmt.Errorf(
			"%s has settings GitBack does not recognise; check spelling and which [table] each setting is under: %w",
			paths.ConfigFile, err,
		)
	}

	return nil
}

// ReadToken reads the GitHub token from GITBACK_TOKEN or the Paths'
// token file, and logs which source was used.
//
// GITBACK_TOKEN always takes precedence over the token file.
//
// logger may be nil (some callers, like doctor, may not have a
// working logger yet) — Emit is nil-safe, so this never panics.
func ReadToken(paths store.Paths, logger *logging.Logger) (string, error) {

	// Read token from environment variable.
	if token := strings.TrimSpace(os.Getenv("GITBACK_TOKEN")); token != "" {

		logger.Emit(
			logging.Events.Config.TokenSourceResolved,
			logging.WithDetails(map[string]any{"source": "env"}),
		)

		return token, nil
	}

	// If no token in environment, read from token file.
	data, err := os.ReadFile(paths.TokenFile)

	// Formatted error message.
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
