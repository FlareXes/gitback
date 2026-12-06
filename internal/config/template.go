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

var parsedTemplate = template.Must(template.New("config.toml").Funcs(template.FuncMap{
	"q":    func(s string) string { return fmt.Sprintf("%q", s) },
	"list": tomlStrings,
}).Parse(configTemplate))

// Write writes the GitBack configuration file with cfg's values and the
// built-in defaults beside them in the comments.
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
