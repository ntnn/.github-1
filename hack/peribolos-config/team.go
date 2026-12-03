package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Privacy values peribolos accepts for a team.
const (
	privacyClosed = "closed"
	privacySecret = "secret"
)

var (
	slugRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,98}$`)
	loginRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38}[A-Za-z0-9])?$`)
)

// Team is one team: its slug, its metadata and its people.
type Team struct {
	Slug        string   `yaml:"-"`
	Name        string   `yaml:"name,omitempty"`
	Description string   `yaml:"description,omitempty"`
	Privacy     string   `yaml:"privacy"`
	Maintainers []string `yaml:"maintainers,omitempty"`
	Members     []string `yaml:"members,omitempty"`
}

// teamFile is the on disk shape. A name is never in the file, so a team cannot
// rename itself: the file name is the slug.
type teamFile struct {
	Name        *string  `yaml:"name,omitempty"`
	Description *string  `yaml:"description"`
	Privacy     *string  `yaml:"privacy"`
	Maintainers []member `yaml:"maintainers"`
	Members     []member `yaml:"members"`
}

// LoadTeam reads and validates the team file at path.
func LoadTeam(path string) (Team, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return Team{}, fmt.Errorf("reading team file: %w", err)
	}
	file, err := decodeTeamFile(path, content)
	if err != nil {
		return Team{}, err
	}
	team := Team{
		Slug:        strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)),
		Name:        value(file.Name),
		Description: value(file.Description),
		Privacy:     privacyClosed,
		Maintainers: logins(file.Maintainers),
		Members:     logins(file.Members),
	}
	if file.Privacy != nil {
		team.Privacy = *file.Privacy
	}
	normal, err := team.normalised()
	if err != nil {
		return Team{}, fmt.Errorf("%s: %w", path, err)
	}
	return normal, nil
}

// decodeTeamFile rejects unknown and repeated keys through KnownFields, and a
// second document, which the decoder would otherwise drop silently.
func decodeTeamFile(path string, content []byte) (teamFile, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)

	var file teamFile
	if err := decoder.Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return teamFile{}, fmt.Errorf("%s: empty file", path)
		}
		return teamFile{}, fmt.Errorf("%s: %w", path, err)
	}
	var extra teamFile
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return teamFile{}, fmt.Errorf("%s: expected exactly one document", path)
	}
	return file, nil
}

// member accepts a bare login or the single key form `github: <login>`.
type member struct {
	login string
}

func (m *member) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		m.login = strings.TrimSpace(node.Value)
		return nil
	case yaml.MappingNode:
		if len(node.Content) != 2 {
			return fmt.Errorf("line %d: a list item holds at most one key", node.Line)
		}
		if key := node.Content[0].Value; key != "github" {
			return fmt.Errorf("line %d: list key %q is not github", node.Line, key)
		}
		m.login = strings.TrimSpace(node.Content[1].Value)
		return nil
	case yaml.DocumentNode, yaml.SequenceNode, yaml.AliasNode:
		return fmt.Errorf("line %d: expected a GitHub login", node.Line)
	default:
		return fmt.Errorf("line %d: unexpected node kind %d", node.Line, node.Kind)
	}
}

func (team Team) normalised() (Team, error) {
	if !slugRE.MatchString(team.Slug) {
		return Team{}, fmt.Errorf("%s is not a team slug, lower case letters, digits and dashes", team.Slug)
	}
	if team.Privacy != privacyClosed && team.Privacy != privacySecret {
		return Team{}, fmt.Errorf("privacy %q is not %s or %s", team.Privacy, privacyClosed, privacySecret)
	}
	out := Team{
		Name:        team.Name,
		Slug:        team.Slug,
		Description: team.Description,
		Privacy:     team.Privacy,
		Maintainers: uniqueLogins(team.Maintainers),
	}
	out.Members = withoutLogins(uniqueLogins(team.Members), out.Maintainers)
	if out.Name == "" {
		out.Name = out.Slug
	}
	if err := checkLogins(out.Slug, append(append([]string{}, out.Maintainers...), out.Members...)); err != nil {
		return Team{}, err
	}
	if len(out.Maintainers)+len(out.Members) == 0 {
		return Team{}, fmt.Errorf("team %s has no one in it", out.Slug)
	}
	return out, nil
}

func logins(members []member) []string {
	out := make([]string, 0, len(members))
	for _, m := range members {
		out = append(out, m.login)
	}
	return out
}

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func checkLogins(slug string, logins []string) error {
	for _, login := range logins {
		if !loginRE.MatchString(login) {
			return fmt.Errorf("%s: %q is not a GitHub login", slug, login)
		}
	}
	return nil
}

// uniqueLogins drops case-insensitive duplicates and sorts, so the rendered
// config is stable across runs.
func uniqueLogins(logins []string) []string {
	if len(logins) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(logins))
	for _, login := range logins {
		key := strings.ToLower(login)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, login)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

func withoutLogins(logins, drop []string) []string {
	excluded := map[string]bool{}
	for _, login := range drop {
		excluded[strings.ToLower(login)] = true
	}
	out := make([]string, 0, len(logins))
	for _, login := range logins {
		if !excluded[strings.ToLower(login)] {
			out = append(out, login)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
