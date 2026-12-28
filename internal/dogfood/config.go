// Package dogfood keeps the repository-specific ci-reporting configuration for
// the legacy ci-dogfood command and workflows. Generic reporting behavior lives
// in internal/reporting.
package dogfood

import (
	_ "embed"

	"github.com/peterjokumsen/ci-reporting/internal/reporting"
)

//go:embed config.json
var configJSON []byte

// Config returns the explicit adapter configuration for this repository.
func Config() reporting.Config {
	config, err := reporting.ParseConfig(configJSON)
	if err != nil {
		panic("invalid embedded dogfood report config: " + err.Error())
	}
	return config
}
