package reporting

import (
	"os"
	"path/filepath"
	"testing"
)

func richTestConfig(t *testing.T) *Config {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "dogfood", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	config, err := ParseConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	return &config
}

func generateRichDashboard(t *testing.T, opts DashboardOptions) (DashboardReport, error) {
	t.Helper()
	opts.Config = richTestConfig(t)
	return GenerateDashboard(opts)
}
