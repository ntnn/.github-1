package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadTeam(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		slug    string
		content string
		want    Team
		wantErr string
	}{
		"bare logins, defaults filled": {
			slug:    "kcp",
			content: "members:\n  - I567861\n  - D040850\n",
			want:    Team{Slug: "kcp", Privacy: privacyClosed, Members: []string{"D040850", "I567861"}},
		},
		"github key entries keep comments": {
			slug:    "kcp",
			content: "description: kcp-dev  # upstream\nmembers:\n  - github: I567861  # Wallus, Nelo-Thara\n",
			want: Team{
				Slug:        "kcp",
				Description: "kcp-dev",
				Privacy:     privacyClosed,
				Members:     []string{"I567861"},
			},
		},
		"description keeps colons and emoji": {
			slug:    "kcp",
			content: "description: \"owners: all 🦸\"\nmembers:\n  - I567861\n",
			want:    Team{Slug: "kcp", Description: "owners: all 🦸", Privacy: privacyClosed, Members: []string{"I567861"}},
		},
		"block scalar description": {
			slug:    "kcp",
			content: "description: |\n  line one\n  line two\nmembers:\n  - I567861\n",
			want:    Team{Slug: "kcp", Description: "line one\nline two\n", Privacy: privacyClosed, Members: []string{"I567861"}},
		},
		"flow sequence decodes": {
			slug:    "kcp",
			content: "privacy: secret\nmembers: [I567861]\n",
			want:    Team{Slug: "kcp", Privacy: privacySecret, Members: []string{"I567861"}},
		},
		"maintainer is not repeated as member": {
			slug:    "kcp",
			content: "maintainers:\n  - I567861\nmembers:\n  - i567861\n  - D040850\n",
			want: Team{
				Slug:        "kcp",
				Privacy:     privacyClosed,
				Maintainers: []string{"I567861"},
				Members:     []string{"D040850"},
			},
		},
		"duplicates collapse regardless of case": {
			slug:    "kcp",
			content: "members:\n  - I567861\n  - i567861\n  - D040850\n",
			want:    Team{Slug: "kcp", Privacy: privacyClosed, Members: []string{"D040850", "I567861"}},
		},
		"no people at all": {
			slug:    "kcp",
			content: "description: nobody\n",
			wantErr: "has no one in it",
		},
		"empty list": {
			slug:    "kcp",
			content: "members: []\n",
			wantErr: "has no one in it",
		},
		"empty list item counts as nobody": {
			slug:    "kcp",
			content: "members:\n  -\n",
			wantErr: "has no one in it",
		},
		"stray empty item is dropped": {
			slug:    "kcp",
			content: "members:\n  -\n  - I567861\n",
			want:    Team{Slug: "kcp", Privacy: privacyClosed, Members: []string{"I567861"}},
		},
		"unknown key": {
			slug:    "kcp",
			content: "owner: someone\nmembers:\n  - I567861\n",
			wantErr: "field owner not found",
		},
		"name key is not accepted": {
			slug:    "kcp",
			content: "name: KCP\nmembers:\n  - I567861\n",
			wantErr: "field name not found",
		},
		"key given twice": {
			slug:    "kcp",
			content: "privacy: closed\nprivacy: secret\nmembers:\n  - I567861\n",
			wantErr: "already defined",
		},
		"list item with two keys": {
			slug:    "kcp",
			content: "members:\n  - {github: I567861, role: admin}\n",
			wantErr: "at most one key",
		},
		"nested list item": {
			slug:    "kcp",
			content: "members:\n  - github: I567861\n    teams:\n",
			wantErr: "at most one key",
		},
		"sequence item is not a login": {
			slug:    "kcp",
			content: "members:\n  - [I567861]\n",
			wantErr: "expected a GitHub login",
		},
		"misspelled list key is rejected not ignored": {
			slug:    "kcp",
			content: "members:\n  - githud: I567861\n",
			wantErr: `list key "githud" is not github`,
		},
		"bad privacy": {
			slug:    "kcp",
			content: "privacy: internal\nmembers:\n  - I567861\n",
			wantErr: `privacy "internal"`,
		},
		"file name must be a slug": {
			slug:    "KCP Team",
			content: "members:\n  - I567861\n",
			wantErr: "not a team slug",
		},
		"bad login": {
			slug:    "kcp",
			content: "members:\n  - 'not a login'\n",
			wantErr: "is not a GitHub login",
		},
		"members must be a list": {
			slug:    "kcp",
			content: "members: I567861\n",
			wantErr: "cannot unmarshal",
		},
		"not a mapping": {
			slug:    "kcp",
			content: "members\n",
			wantErr: "cannot unmarshal",
		},
		"empty file": {
			slug:    "kcp",
			content: "# nothing here\n",
			wantErr: "empty file",
		},
		"two documents": {
			slug:    "kcp",
			content: "members:\n  - I567861\n---\nprivacy: secret\n",
			wantErr: "expected exactly one document",
		},
		"broken yaml surfaces the parse error": {
			slug:    "kcp",
			content: "description: \"oops\nmembers:\n  - I567861\n",
			wantErr: "yaml:",
		},
	}

	for title, cas := range cases {
		t.Run(title, func(t *testing.T) {
			t.Parallel()

			slug := cas.slug
			if slug == "" {
				slug = "kcp"
			}
			path := filepath.Join(t.TempDir(), slug+".yml")
			if err := os.WriteFile(path, []byte(cas.content), 0o600); err != nil {
				t.Fatalf("writing fixture: %v", err)
			}

			got, err := LoadTeam(path)
			if cas.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), cas.wantErr) {
					t.Fatalf("expected an error naming %q, got %v", cas.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, cas.want) {
				t.Errorf("team mismatch:\n got %+v\nwant %+v", got, cas.want)
			}
		})
	}
}
