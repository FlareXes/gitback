// Package config loads, validates and writes config.toml: the few settings a
// person may change (where mirrors and snapshots go, how many workers, how
// many snapshots to keep, log retention, free-disk threshold).
//
// Everything else, such as the log location, the token file and the lock
// file, is fixed by store.Paths and deliberately not configurable.
//
// Load never falls back to defaults: a missing file is an error that tells
// the person to run `gitback init`, because an unattended backup must not
// quietly run on settings nobody chose. The token is not part of Config; it
// comes from GITBACK_TOKEN or the token file (ReadToken).
//
// viper, the TOML reader, is used only in this package. config.toml.tmpl is
// the short, commented file `gitback init` writes; example.toml is the longer
// reference printed by `gitback config example`.
package config
