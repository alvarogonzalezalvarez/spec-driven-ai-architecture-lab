package repocheck

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"
)

// AC-21: without these rules buf breaking lets a contract change through, and
// without this test no CI step would notice that one is gone. Only their
// presence in breaking.use is checked; the exceptions that buf.yaml describes are
// left to the review.
func TestRepo_AC21_BufBreakingRules(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(root, "buf.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Breaking struct {
			Use []string `yaml:"use"`
		} `yaml:"breaking"`
	}
	if err := yaml.Unmarshal(content, &config); err != nil {
		t.Fatal(err)
	}

	for _, rule := range []string{"WIRE_JSON", "RPC_NO_DELETE", "PACKAGE_SERVICE_NO_DELETE", "PACKAGE_NO_DELETE"} {
		if !slices.Contains(config.Breaking.Use, rule) {
			t.Errorf("breaking.use in buf.yaml lacks %s", rule)
		}
	}
}
