package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	ghasSlug               = "ghas-admin-security-validation-and-testing"
	ghasName               = "GHAS admin - Security Validation and Testing"
	ghasSourceSlug         = "ghas-admin-security-validation-and-testing-1"
	githubPageSize         = 100
	githubMaxPages         = 1000
	githubMaxResponseBytes = 4 << 20
)

type githubAPI struct {
	endpoint string
	token    string
	do       func(*http.Request) (*http.Response, error)
}

func (api githubAPI) loadGHAS(ctx context.Context, orgName string) (Team, error) {
	if !loginRE.MatchString(orgName) {
		return Team{}, fmt.Errorf("%q is not an organisation login", orgName)
	}
	endpoint, err := url.Parse(api.endpoint)
	if err != nil {
		return Team{}, fmt.Errorf("parsing GitHub endpoint: %w", err)
	}
	if (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return Team{}, fmt.Errorf("invalid GitHub endpoint")
	}
	if strings.TrimSpace(api.token) == "" || strings.ContainsAny(api.token, "\r\n") {
		return Team{}, fmt.Errorf("GH_TOKEN or GITHUB_TOKEN must contain a token with access to org team members")
	}

	if api.do == nil {
		return Team{}, fmt.Errorf("GitHub request function is required")
	}

	var members []string
	for page := 1; ; page++ {
		if page > githubMaxPages {
			return Team{}, fmt.Errorf("GHAS membership exceeds %d pages", githubMaxPages)
		}
		var users []struct {
			Login string `json:"login"`
		}
		path := fmt.Sprintf("/orgs/%s/teams/%s/members?per_page=%d&page=%d", orgName, ghasSourceSlug, githubPageSize, page)
		if err := api.get(ctx, path, &users); err != nil {
			return Team{}, err
		}
		if users == nil {
			return Team{}, fmt.Errorf("GHAS membership response is not a list")
		}
		for _, user := range users {
			if err := checkLogins(ghasSlug, []string{user.Login}); err != nil {
				return Team{}, err
			}
			members = append(members, user.Login)
		}
		if len(users) < githubPageSize {
			break
		}
	}

	team := Team{
		Slug:        ghasSlug,
		Name:        ghasName,
		Description: "Synced from org team '" + ghasSourceSlug + "'",
		Privacy:     privacySecret,
	}
	for _, login := range uniqueLogins(members) {
		var user struct {
			Login       string          `json:"login"`
			SuspendedAt json.RawMessage `json:"suspended_at"`
		}
		if err := api.get(ctx, "/users/"+login, &user); err != nil {
			return Team{}, err
		}
		if !strings.EqualFold(user.Login, login) || len(user.SuspendedAt) == 0 {
			return Team{}, fmt.Errorf("user %s response lacks login or suspension status", login)
		}
		if string(user.SuspendedAt) == "null" {
			team.Members = append(team.Members, user.Login)
			continue
		}
		var suspendedAt string
		if err := json.Unmarshal(user.SuspendedAt, &suspendedAt); err != nil || suspendedAt == "" {
			return Team{}, fmt.Errorf("user %s has invalid suspension status", login)
		}
	}
	return team.normalised()
}

func (api githubAPI) get(ctx context.Context, path string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(api.endpoint, "/")+path, http.NoBody)
	if err != nil {
		return fmt.Errorf("creating GitHub request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+api.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := api.do(req)
	if err != nil {
		return fmt.Errorf("requesting GitHub %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("requesting GitHub %s: HTTP %d", path, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, githubMaxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("reading GitHub %s: %w", path, err)
	}
	if len(body) > githubMaxResponseBytes {
		return fmt.Errorf("GitHub %s response exceeds %d bytes", path, githubMaxResponseBytes)
	}
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("decoding GitHub %s: %w", path, err)
	}
	return nil
}
