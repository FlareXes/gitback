// internal/config/config.go

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/runtime"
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
}

type StorageConfig struct {
	MirrorRoot string `mapstructure:"mirror_root"`
}

type SnapshotConfig struct {
	OutputDirectory string `mapstructure:"output_directory"`
	Retention       int    `mapstructure:"retention"`
}

type SyncConfig struct {
	Workers       int `mapstructure:"workers"`
	RetryAttempts int `mapstructure:"retry_attempts"`
}

type HealthConfig struct {
	MinimumFreeDiskPercent uint8 `mapstructure:"minimum_free_disk_percent"`
}

type LoggingConfig struct {
	// <= 0 disables pruning; log files are kept forever.
	RetentionDays int `mapstructure:"retention_days"`

	// The N most recent log files are never deleted, regardless of
	// RetentionDays.
	MinKeep int `mapstructure:"min_keep"`
}

// RepositoryMirrorRoot, GistMirrorRoot, and QuarantineDir are DERIVED from
// the user-configured MirrorRoot. They are fixed GitBack conventions, not
// separate settings.
func (c Config) RepositoryMirrorRoot() string {
	return filepath.Join(c.Storage.MirrorRoot, "repositories")
}

func (c Config) GistMirrorRoot() string {
	return filepath.Join(c.Storage.MirrorRoot, "gists")
}

// QuarantineDir holds mirrors that failed validation. It lives inside
// MirrorRoot, beside "repositories" and "gists", for two reasons: quarantining
// is a rename, which only works within one filesystem, and a location derived
// from MirrorRoot's parent depends on guessing what that parent is.
//
// Invariant: MirrorRoot is not "all mirrors". Only its "repositories" and
// "gists" subdirectories are. Everything that scans MirrorRoot (orphan
// detection, health) and the snapshot archive must read those two
// subdirectories and nothing else; anything new that walks MirrorRoot must
// do the same, or quarantined copies will be mistaken for live mirrors.
func (c Config) QuarantineDir() string {
	return filepath.Join(c.Storage.MirrorRoot, "quarantine")
}

// Default returns the default configuration, given a resolved Layout so
// that default mirror/snapshot paths sit alongside GitBack's other data.
func Default(layout runtime.Layout) Config {
	return Config{
		GitHub: GitHubConfig{BackupGists: true},
		Storage: StorageConfig{
			MirrorRoot: filepath.Join(layout.DataDir, "mirrors"),
		},
		Snapshot: SnapshotConfig{
			OutputDirectory: filepath.Join(layout.DataDir, "snapshots"),
			Retention:       0,
		},
		Sync: SyncConfig{
			Workers:       3,
			RetryAttempts: 3,
		},
		Health: HealthConfig{
			MinimumFreeDiskPercent: 20,
		},
		Logging: LoggingConfig{
			RetentionDays: 30,
			MinKeep:       10,
		},
	}
}

// Write writes the GitBack configuration file.
func Write(path string, cfg Config) error {
	content := fmt.Sprintf(`# GitBack configuration

[github]
backup_gists = %t

[storage]
mirror_root = %q

[snapshot]
output_directory = %q
retention = %d

[sync]
workers = %d
retry_attempts = %d

[health]
minimum_free_disk_percent = %d

[logging]
retention_days = %d
min_keep = %d
`,
		cfg.GitHub.BackupGists,
		cfg.Storage.MirrorRoot,
		cfg.Snapshot.OutputDirectory,
		cfg.Snapshot.Retention,
		cfg.Sync.Workers,
		cfg.Sync.RetryAttempts,
		cfg.Health.MinimumFreeDiskPercent,
		cfg.Logging.RetentionDays,
		cfg.Logging.MinKeep,
	)

	return os.WriteFile(path, []byte(content), 0600)
}

// Load reads and validates configuration using the given Layout to locate
// config.toml. It never falls back to defaults — a missing config file is
// a hard error, since GitBack shouldn't silently run on unconfigured
// defaults. Run `gitback init` to create one.
func Load(layout runtime.Layout) (*Config, error) {

	if _, err := os.Stat(layout.ConfigFile); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf(
				"config file not found at %s; run `gitback init`",
				layout.ConfigFile,
			)
		}
		return nil, err
	}

	cfg := Default(layout)

	if err := ReadConfig(layout, &cfg); err != nil {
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

func ReadConfig(layout runtime.Layout, cfg *Config) error {
	v := viper.New()
	v.SetConfigFile(layout.ConfigFile)
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		return err
	}

	return v.Unmarshal(cfg)
}

// ReadToken reads the GitHub token from GITBACK_TOKEN or the layout's
// token file, and logs which source was used.
//
// GITBACK_TOKEN always takes precedence over the token file.
//
// logger may be nil (some callers, like doctor, may not have a
// working logger yet) — Emit is nil-safe, so this never panics.
func ReadToken(layout runtime.Layout, logger *logging.Logger) (string, error) {

	// Read token from environment variable.
	if token := strings.TrimSpace(os.Getenv("GITBACK_TOKEN")); token != "" {

		logger.Emit(
			logging.Events.Config.TokenSourceResolved,
			logging.WithDetails(map[string]any{"source": "env"}),
		)

		return token, nil
	}

	// If no token in environment, read from token file.
	data, err := os.ReadFile(layout.TokenFile)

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
