package config

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"text/template"

	"github.com/flarexes/gitback/internal/store"
)

// configTemplate is the config.toml that `gitback init` writes: every
// setting with a short comment, the values it accepts and its default. It
// is one file, so what the user is told and what is written cannot drift
// apart; template_test.go holds it to the struct and to Default.
//
//go:embed config.toml.tmpl
var configTemplate string

// parsedTemplate is the template parsed once when the package loads. Must
// makes a syntax error in the template a panic at start-up, and so a failure
// of the tests, and not an error a person meets while running init. The "q"
// and "list" functions quote a string and write a string list as TOML.
var parsedTemplate = template.Must(template.New("config.toml").Funcs(template.FuncMap{
	"q":    func(s string) string { return fmt.Sprintf("%q", s) },
	"list": tomlStrings,
}).Parse(configTemplate))

// Write renders the template into the file at path, with the values of cfg as
// the settings and the built-in defaults named in the comments, so a person
// can see what they would be changing from. An existing file is replaced;
// deciding whether that is allowed belongs to the caller (init only writes one
// where there is none). The file is private to its owner (0600).
func Write(path string, cfg Config) error {

	// Only the path settings depend on Paths, and the comments do not show
	// them, so empty Paths is enough to read the other defaults.
	data := struct{ V, D Config }{V: cfg, D: Default(store.Paths{})}

	var out bytes.Buffer
	if err := parsedTemplate.Execute(&out, data); err != nil {
		return fmt.Errorf("render config: %w", err)
	}

	return os.WriteFile(path, out.Bytes(), 0600)
}
