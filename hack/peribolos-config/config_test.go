package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func writeTeams(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	return dir
}

func TestBuildOrg(t *testing.T) {
	t.Parallel()

	healthy := map[string]string{
		"admins.yml":       "members:\n  - D032864\n  - I567861\n",
		"contributors.yml": "description: heroes\nmaintainers:\n  - I567861\nmembers:\n  - D040850\n  - d032864\n",
		"kcp.yml":          "privacy: secret\nmembers:\n  - D056754\n",
	}

	t.Run("owners come from the admins team and are not listed as members", func(t *testing.T) {
		t.Parallel()

		org, err := BuildOrg(writeTeams(t, healthy), "admins", Team{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := []string{"D032864", "I567861"}; !reflect.DeepEqual(org.Admins, want) {
			t.Errorf("admins = %v, want %v", org.Admins, want)
		}
		if want := []string{"D040850", "D056754"}; !reflect.DeepEqual(org.Members, want) {
			t.Errorf("members = %v, want %v (owners and duplicates must drop out)", org.Members, want)
		}
		if want := []string{"admins", "contributors", "kcp"}; !reflect.DeepEqual(slugs(org), want) {
			t.Errorf("teams = %v, want %v", slugs(org), want)
		}
	})

	t.Run("the admins team stays a team", func(t *testing.T) {
		t.Parallel()

		org, err := BuildOrg(writeTeams(t, healthy), "admins", Team{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(org.Teams["admins"].Members) != 2 {
			t.Errorf("admins team lost its members: %+v", org.Teams["admins"])
		}
	})

	cases := map[string]struct {
		files  map[string]string
		want   string
		admins string
	}{
		"no admins file": {
			files: map[string]string{"contributors.yml": "members:\n  - I567861\n"},
			want:  "the org admins would be unrecoverable",
		},
		"admins team empty": {
			files: map[string]string{"admins.yml": "description: nobody\n", "kcp.yml": "members: [I567861]\n"},
			want:  "has no one in it",
		},
		"only admins": {
			files: map[string]string{"admins.yml": "members:\n  - I567861\n"},
			want:  "refusing to empty the org",
		},
		"no files at all": {
			files: map[string]string{"README.md": "not a team\n"},
			want:  "no team files",
		},
		"admins team overridden": {
			files:  map[string]string{"owners.yml": "members:\n  - I567861\n", "kcp.yml": "members:\n  - D040850\n"},
			admins: "owners",
		},
	}

	for title, cas := range cases {
		t.Run(title, func(t *testing.T) {
			t.Parallel()

			admins := cas.admins
			if admins == "" {
				admins = "admins"
			}
			org, err := BuildOrg(writeTeams(t, cas.files), admins, Team{})
			if cas.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !reflect.DeepEqual(org.Admins, []string{"I567861"}) || !reflect.DeepEqual(org.Members, []string{"D040850"}) {
					t.Errorf("unexpected org: %+v", org)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), cas.want) {
				t.Fatalf("expected an error naming %q, got %v", cas.want, err)
			}
		})
	}
}

func TestOrg_YAML(t *testing.T) {
	t.Parallel()

	org := Org{
		Admins:  []string{"D032864"},
		Members: []string{"D040850", "I567861"},
		Teams: map[string]Team{
			"contributors": {
				Slug:        "contributors",
				Description: "heroes 🦸",
				Privacy:     privacyClosed,
				Maintainers: []string{"I567861"},
				Members:     []string{"D040850"},
			},
			"admins": {Slug: "admins", Privacy: privacyClosed, Members: []string{"D032864"}},
			"kcp":    {Slug: "kcp", Description: "kcp: dev", Privacy: privacySecret},
		},
	}

	got, err := org.YAML("openmcp")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := `orgs:
  openmcp:
    admins:
      - D032864
    members:
      - D040850
      - I567861
    teams:
      admins:
        privacy: closed
        members:
          - D032864
      contributors:
        description: "heroes \U0001F9B8"
        privacy: closed
        maintainers:
          - I567861
        members:
          - D040850
      kcp:
        description: 'kcp: dev'
        privacy: secret
`
	if got != want {
		t.Errorf("rendered config mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	again, err := org.YAML("openmcp")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if again != got {
		t.Error("rendering is not deterministic across runs")
	}

	var round config
	if err := yaml.Unmarshal([]byte(got), &round); err != nil {
		t.Fatalf("the rendered config does not parse: %v", err)
	}
	if got := round.Orgs["openmcp"].Teams["contributors"].Description; got != "heroes 🦸" {
		t.Errorf("description round-trip = %q, want %q", got, "heroes 🦸")
	}
	if got := round.Orgs["openmcp"].Teams["kcp"].Description; got != "kcp: dev" {
		t.Errorf("colon description round-trip = %q, want %q", got, "kcp: dev")
	}
}

func TestRunWritesFile(t *testing.T) {
	t.Parallel()

	dir := writeTeams(t, map[string]string{
		"admins.yml": "members:\n  - I567861\n",
		"kcp.yml":    "members:\n  - D040850\n",
	})
	output := filepath.Join(t.TempDir(), "peribolos.yaml")

	if err := run(t.Context(), runOptions{
		teams:      dir,
		orgName:    "openmcp",
		adminsTeam: "admins",
		output:     output,
		loadGHAS: func(context.Context) (Team, error) {
			return Team{Slug: ghasSlug, Privacy: privacySecret, Members: []string{"D040850"}}, nil
		},
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	content, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("reading the config: %v", err)
	}
	if !strings.Contains(string(content), "  openmcp:") {
		t.Errorf("config does not name the org:\n%s", content)
	}
	info, err := os.Stat(output)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("config mode = %v, want 0644 so the peribolos container can read it", info.Mode().Perm())
	}
}

func TestRunRejectsBadTarget(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		teams, org, admins, want string
	}{
		"missing teams":   {org: "openmcp", want: "--teams is required"},
		"missing org":     {teams: "/tmp", want: "--org is required"},
		"bad org login":   {teams: "/tmp", org: "not a login", want: "not an organisation login"},
		"bad admins slug": {teams: "/tmp", org: "openmcp", admins: "Admins Team", want: "not a team slug"},
	}

	for title, cas := range cases {
		t.Run(title, func(t *testing.T) {
			t.Parallel()

			err := run(t.Context(), runOptions{
				teams:      cas.teams,
				orgName:    cas.org,
				adminsTeam: cas.admins,
			})
			if err == nil || !strings.Contains(err.Error(), cas.want) {
				t.Fatalf("expected an error naming %q, got %v", cas.want, err)
			}
		})
	}
}

func slugs(org Org) []string {
	out := make([]string, 0, len(org.Teams))
	for slug := range org.Teams {
		out = append(out, slug)
	}
	sort.Strings(out)
	return out
}
