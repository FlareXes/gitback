package config

import _ "embed"

// Example is a fully commented config.toml listing every setting, its
// default and notes on edge cases. `gitback config example` prints it.
//
// It is a plain file (example.toml) rather than a Go string so it reads and
// diffs like the config people will actually write. A test keeps it in step
// with Default and the validator.
//
//go:embed example.toml
var Example string
