package repocheck

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"
)

type dependabotConfig struct {
	Version int                `yaml:"version"`
	Updates []dependabotUpdate `yaml:"updates"`
}

type dependabotUpdate struct {
	Ecosystem string `yaml:"package-ecosystem"`
	Directory string `yaml:"directory"`
	Schedule  struct {
		Interval string `yaml:"interval"`
	} `yaml:"schedule"`
	CommitMessage struct {
		Prefix string `yaml:"prefix"`
	} `yaml:"commit-message"`
	Groups   map[string]dependabotGroup `yaml:"groups"`
	Cooldown *dependabotCooldown        `yaml:"cooldown"`
	Ignore   []dependabotIgnore         `yaml:"ignore"`
}

type dependabotGroup struct {
	Patterns    []string `yaml:"patterns"`
	UpdateTypes []string `yaml:"update-types"`
}

type dependabotCooldown struct {
	DefaultDays     int `yaml:"default-days"`
	SemverMajorDays int `yaml:"semver-major-days"`
}

type dependabotIgnore struct {
	Name        string   `yaml:"dependency-name"`
	UpdateTypes []string `yaml:"update-types"`
}

const (
	major = "version-update:semver-major"
	minor = "version-update:semver-minor"
)

// AC-22: grouped weekly updates for the five ecosystems. The cooldown and ignore
// entries keep the proposals within the version policy of ADR-002, and are
// compared exactly, so that one cannot be added or lost unnoticed.
func TestRepo_AC22_DependabotUpdates(t *testing.T) {
	file, err := os.Open(filepath.Join(root, ".github", "dependabot.yml"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()

	// A misspelt key would be ignored by a lenient decoder.
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	var config dependabotConfig
	if err := decoder.Decode(&config); err != nil {
		t.Fatal(err)
	}
	if config.Version != 2 {
		t.Errorf("version is %d, want 2", config.Version)
	}

	// default-days is explicit although the documentation gives 3 as its default
	// (spec 01, section 4).
	majorAfter90Days := &dependabotCooldown{DefaultDays: 3, SemverMajorDays: 90}
	want := []struct {
		ecosystem, directory string
		cooldown             *dependabotCooldown
		ignore               []dependabotIgnore
	}{
		{ecosystem: "github-actions", directory: "/"},
		{ecosystem: "gomod", directory: "/", cooldown: majorAfter90Days},
		{ecosystem: "npm", directory: "/web", cooldown: majorAfter90Days},
		{ecosystem: "docker", directory: "/", ignore: []dependabotIgnore{
			{Name: "node", UpdateTypes: []string{major}},
			// A Go feature release is a SemVer minor.
			{Name: "golang", UpdateTypes: []string{major, minor}},
		}},
		{ecosystem: "docker-compose", directory: "/", ignore: []dependabotIgnore{
			{Name: "postgres", UpdateTypes: []string{major}},
			{Name: "navikt/mock-oauth2-server", UpdateTypes: []string{major}},
		}},
	}

	updates := map[string]dependabotUpdate{}
	for _, u := range config.Updates {
		updates[u.Ecosystem] = u
	}
	if len(config.Updates) != len(want) {
		t.Errorf("%d update entries, want %d", len(config.Updates), len(want))
	}

	wantGroups := map[string]dependabotGroup{
		"minor-and-patch": {Patterns: []string{"*"}, UpdateTypes: []string{"minor", "patch"}},
	}
	for _, w := range want {
		t.Run(w.ecosystem, func(t *testing.T) {
			u, ok := updates[w.ecosystem]
			if !ok {
				t.Fatal("not declared")
			}
			if u.Directory != w.directory {
				t.Errorf("directory is %q, want %q", u.Directory, w.directory)
			}
			if u.Schedule.Interval != "weekly" {
				t.Errorf("interval is %q, want weekly", u.Schedule.Interval)
			}
			if u.CommitMessage.Prefix != "chore(deps)" {
				t.Errorf("commit prefix is %q, want chore(deps)", u.CommitMessage.Prefix)
			}
			if !reflect.DeepEqual(u.Groups, wantGroups) {
				t.Errorf("groups are %+v, want %+v", u.Groups, wantGroups)
			}
			if !reflect.DeepEqual(u.Cooldown, w.cooldown) {
				t.Errorf("cooldown is %+v, want %+v", u.Cooldown, w.cooldown)
			}
			if !reflect.DeepEqual(u.Ignore, w.ignore) {
				t.Errorf("ignore is %+v, want %+v", u.Ignore, w.ignore)
			}
		})
	}
}
