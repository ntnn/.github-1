package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"
)

func main() {
	teams := flag.String("teams", "", "directory of team files, named <team-slug>.yml")
	login := flag.String("org", "", "organisation login")
	adminsTeam := flag.String("admins-team", "admins", "team whose members are the org owners")
	output := flag.String("output", "", "write the config here, default stdout")
	host := os.Getenv("GHE_HOST")
	if host == "" {
		host = "github.tools.sap"
	}
	endpoint := flag.String("github-endpoint", "https://"+host+"/api/v3", "GitHub REST API endpoint")
	flag.Parse()

	token := os.Getenv("GH_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	api := githubAPI{
		endpoint: *endpoint,
		token:    token,
		do:       client.Do,
	}
	opts := runOptions{
		teams:      *teams,
		orgName:    *login,
		adminsTeam: *adminsTeam,
		output:     *output,
		loadGHAS: func(ctx context.Context) (Team, error) {
			return api.loadGHAS(ctx, *login)
		},
	}
	if err := run(context.Background(), opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type runOptions struct {
	teams      string
	orgName    string
	adminsTeam string
	output     string
	loadGHAS   func(context.Context) (Team, error)
}

func run(ctx context.Context, opts runOptions) error {
	teams, orgName, adminsTeam, output := opts.teams, opts.orgName, opts.adminsTeam, opts.output
	if teams == "" {
		return fmt.Errorf("--teams is required")
	}
	if orgName == "" {
		return fmt.Errorf("--org is required")
	}
	if !loginRE.MatchString(orgName) {
		return fmt.Errorf("%q is not an organisation login", orgName)
	}
	if !slugRE.MatchString(adminsTeam) {
		return fmt.Errorf("%q is not a team slug", adminsTeam)
	}

	if opts.loadGHAS == nil {
		return fmt.Errorf("GHAS membership loader is required")
	}
	ghas, err := opts.loadGHAS(ctx)
	if err != nil {
		return fmt.Errorf("loading current GHAS members: %w", err)
	}
	if ghas.Slug != ghasSlug {
		return fmt.Errorf("GHAS membership loader returned no GHAS team")
	}
	org, err := BuildOrg(teams, adminsTeam, ghas)
	if err != nil {
		return err
	}
	cfg, err := org.YAML(orgName)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "admins=%d members=%d teams=%d\n", len(org.Admins), len(org.Members), len(org.Teams))

	if output == "" {
		fmt.Print(cfg)
		return nil
	}
	if err := os.WriteFile(output, []byte(cfg), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", output, err)
	}
	return nil
}
