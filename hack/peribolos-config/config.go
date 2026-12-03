package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Org is the desired state of one organisation, as peribolos reads it.
type Org struct {
	Admins  []string        `yaml:"admins"`
	Members []string        `yaml:"members"`
	Teams   map[string]Team `yaml:"teams"`
}

// config is a peribolos full config document.
type config struct {
	Orgs map[string]Org `yaml:"orgs"`
}

// BuildOrg uses the admins team as the sole source of org owners.
func BuildOrg(dir, adminsTeam string, ghas Team) (Org, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Org{}, fmt.Errorf("listing team files: %w", err)
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if ext := filepath.Ext(entry.Name()); ext == ".yml" || ext == ".yaml" {
			files = append(files, entry.Name())
		}
	}
	if len(files) == 0 {
		return Org{}, fmt.Errorf("no team files in %s", dir)
	}
	sort.Strings(files)

	teams := map[string]Team{}
	var order []string
	for _, name := range files {
		if strings.TrimSuffix(name, filepath.Ext(name)) == ghasSlug {
			continue
		}
		team, err := LoadTeam(filepath.Join(dir, name))
		if err != nil {
			return Org{}, err
		}
		if _, again := teams[team.Slug]; again {
			return Org{}, fmt.Errorf("%s is declared twice, names differing only in case collide", team.Slug)
		}
		teams[team.Slug] = team
		order = append(order, team.Slug)
	}

	if ghas.Slug != "" {
		if ghas.Slug != ghasSlug {
			return Org{}, fmt.Errorf("expected GHAS team, got %q", ghas.Slug)
		}
		team, err := ghas.normalised()
		if err != nil {
			return Org{}, err
		}
		teams[team.Slug] = team
		order = append(order, team.Slug)
	}

	admins, ok := teams[adminsTeam]
	if !ok {
		return Org{}, fmt.Errorf("no %s.yml: the org admins would be unrecoverable", adminsTeam)
	}
	owners := uniqueLogins(append(append([]string{}, admins.Maintainers...), admins.Members...))
	if len(owners) == 0 {
		return Org{}, fmt.Errorf("%s.yml has no owners", adminsTeam)
	}

	var everyone []string
	for _, slug := range order {
		if slug == adminsTeam {
			continue
		}
		team := teams[slug]
		everyone = append(everyone, append(append([]string{}, team.Maintainers...), team.Members...)...)
	}
	members := withoutLogins(uniqueLogins(everyone), owners)
	if len(members) == 0 {
		return Org{}, fmt.Errorf("no org members outside the %s team, refusing to empty the org", adminsTeam)
	}

	return Org{Admins: owners, Members: members, Teams: teams}, nil
}

// YAML renders the config for orgName.
func (org Org) YAML(orgName string) (string, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(config{Orgs: map[string]Org{orgName: org}}); err != nil {
		return "", fmt.Errorf("rendering config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return "", fmt.Errorf("closing the encoder: %w", err)
	}
	return out.String(), nil
}
