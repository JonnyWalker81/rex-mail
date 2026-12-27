// Package examples holds the sample files that the programs carry.
package examples

import _ "embed"

// Config is a configuration file with every account commented out.
//
//go:embed config.toml
var Config []byte
