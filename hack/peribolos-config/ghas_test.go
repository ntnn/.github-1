package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeResponse(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()

	if _, err := fmt.Fprint(w, body); err != nil {
		t.Error(err)
	}
}

func TestGithubAPI_loadGHAS(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		members string
		user    string
		status  int
		want    []string
		wantErr bool
	}{
		"active member":             {members: `[{"login":"active"}]`, user: `{"login":"active","suspended_at":null}`, want: []string{"active"}},
		"suspended member":          {members: `[{"login":"active"},{"login":"suspended"}]`, user: `{"login":"active","suspended_at":null}`, want: []string{"active"}},
		"missing suspension status": {members: `[{"login":"active"}]`, user: `{"login":"active"}`, wantErr: true},
		"invalid suspension status": {members: `[{"login":"active"}]`, user: `{"login":"active","suspended_at":false}`, wantErr: true},
		"mismatched user":           {members: `[{"login":"active"}]`, user: `{"login":"other","suspended_at":null}`, wantErr: true},
		"empty team":                {members: `[]`, wantErr: true},
		"null membership list":      {members: `null`, wantErr: true},
		"invalid login":             {members: `[{"login":"../other"}]`, wantErr: true},
		"invalid JSON":              {members: `[`, wantErr: true},
		"API failure":               {status: http.StatusForbidden, wantErr: true},
	}
	for title, cas := range cases {
		t.Run(title, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
					t.Error("missing GitHub authentication or API version")
				}
				if cas.status != 0 {
					w.WriteHeader(cas.status)
					return
				}
				switch r.URL.Path {
				case "/api/v3/orgs/example/teams/" + ghasSourceSlug + "/members":
					if r.URL.Query().Get("per_page") != "100" || r.URL.Query().Get("page") != "1" {
						t.Errorf("unexpected pagination: %s", r.URL.RawQuery)
					}
					writeResponse(t, w, cas.members)
				case "/api/v3/users/active":
					writeResponse(t, w, cas.user)
				case "/api/v3/users/suspended":
					writeResponse(t, w, `{"login":"suspended","suspended_at":"2026-11-28T14:28:21Z"}`)
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(server.Close)
			api := githubAPI{endpoint: server.URL + "/api/v3", token: "test-token", do: server.Client().Do}
			team, err := api.loadGHAS(t.Context(), "example")
			if cas.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(team.Members, cas.want) {
				t.Errorf("members = %v, want %v", team.Members, cas.want)
			}
			if team.Slug != ghasSlug || team.Name != ghasName || team.Privacy != privacySecret {
				t.Errorf("unexpected team metadata: %+v", team)
			}
		})
	}
}

func TestGithubAPI_loadGHASPagination(t *testing.T) {
	t.Parallel()

	pages, profiles := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/orgs/example/teams/"+ghasSourceSlug+"/members" {
			pages++
			if r.URL.Query().Get("page") == "1" {
				users := make([]map[string]string, githubPageSize)
				for i := range users {
					users[i] = map[string]string{"login": "active"}
				}
				if err := json.NewEncoder(w).Encode(users); err != nil {
					t.Error(err)
				}
				return
			}
			writeResponse(t, w, `[{"login":"other"}]`)
			return
		}
		profiles++
		writeResponse(t, w, fmt.Sprintf(`{"login":%q,"suspended_at":null}`, filepath.Base(r.URL.Path)))
	}))
	t.Cleanup(server.Close)
	api := githubAPI{endpoint: server.URL, token: "test-token", do: server.Client().Do}
	team, err := api.loadGHAS(t.Context(), "example")
	if err != nil {
		t.Fatal(err)
	}
	if pages != 2 || profiles != 2 || !reflect.DeepEqual(team.Members, []string{"active", "other"}) {
		t.Errorf("pages=%d profiles=%d members=%v", pages, profiles, team.Members)
	}
}

func TestBuildOrgLiveGHAS(t *testing.T) {
	t.Parallel()

	dir := writeTeams(t, map[string]string{
		"admins.yml":       "members: [owner]\n",
		ghasSlug + ".yml":  "invalid: [yaml\n",
		ghasSlug + ".yaml": "members: [stale, suspended]\n",
	})
	ghas := Team{Slug: ghasSlug, Name: ghasName, Privacy: privacySecret, Members: []string{"active"}}
	org, err := BuildOrg(dir, "admins", ghas)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(org.Members, []string{"active"}) || !reflect.DeepEqual(org.Teams[ghasSlug], ghas) {
		t.Errorf("live GHAS must replace stale files: %+v", org)
	}
}

func TestRunGHASFailure(t *testing.T) {
	t.Parallel()

	output := filepath.Join(t.TempDir(), "peribolos.yaml")
	if err := os.WriteFile(output, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("GHAS unavailable")
	err := run(t.Context(), runOptions{
		teams:      t.TempDir(),
		orgName:    "openmcp",
		adminsTeam: "admins",
		output:     output,
		loadGHAS:   func(context.Context) (Team, error) { return Team{}, failure },
	})
	if !errors.Is(err, failure) {
		t.Fatalf("expected loader error, got %v", err)
	}
	content, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "unchanged" {
		t.Error("failed GHAS fetch overwrote output")
	}
}
