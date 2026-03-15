package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

const (
	version     = "2.0.0"
	apiTimeout  = 30 * time.Second
	copyTimeout = 5 * time.Minute
	perPage     = 100
)

// Variable represents a single GitLab CI/CD variable.
type Variable struct {
	VariableType     string `json:"variable_type"`
	Key              string `json:"key"`
	Value            string `json:"value"`
	Protected        bool   `json:"protected"`
	Masked           bool   `json:"masked"`
	Raw              bool   `json:"raw"`
	EnvironmentScope string `json:"environment_scope"`
}

// varsFile is the JSON format accepted by --vars-file.
// Backward-compatible with the original keys-only format.
type varsFile struct {
	Variables []struct {
		Key string `json:"key"`
	} `json:"variables"`
}

// gitlabClient wraps the GitLab REST API with authentication and timeouts.
type gitlabClient struct {
	baseURL string
	token   string
	http    *http.Client
}

func newClient(baseURL, token string) *gitlabClient {
	return &gitlabClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: apiTimeout},
	}
}

// do builds and executes an authenticated request.
func (c *gitlabClient) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(req)
}

// checkStatus returns nil if resp.StatusCode matches expected, otherwise an error with the response body.
func checkStatus(resp *http.Response, expected int) error {
	if resp.StatusCode == expected {
		return nil
	}
	b, _ := io.ReadAll(resp.Body)
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
}

// listVars fetches all CI/CD variables for a project, following GitLab pagination.
func (c *gitlabClient) listVars(ctx context.Context, project string) ([]Variable, error) {
	var all []Variable
	for page := 1; ; page++ {
		path := fmt.Sprintf("/api/v4/projects/%s/variables?per_page=%d&page=%d",
			url.PathEscape(project), perPage, page)
		resp, err := c.do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, fmt.Errorf("list variables: %w", err)
		}
		// Close body per iteration — defer would only run at function return.
		var batch []Variable
		err = func() error {
			defer resp.Body.Close()
			if err := checkStatus(resp, http.StatusOK); err != nil {
				return err
			}
			return json.NewDecoder(resp.Body).Decode(&batch)
		}()
		if err != nil {
			return nil, fmt.Errorf("list variables (page %d): %w", page, err)
		}
		all = append(all, batch...)
		if len(batch) < perPage {
			break // Last page reached.
		}
	}
	return all, nil
}

// getVar fetches a single CI/CD variable by key, preserving its full metadata.
func (c *gitlabClient) getVar(ctx context.Context, project, key string) (*Variable, error) {
	path := fmt.Sprintf("/api/v4/projects/%s/variables/%s",
		url.PathEscape(project), url.PathEscape(key))
	resp, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", key, err)
	}
	defer resp.Body.Close()
	if err := checkStatus(resp, http.StatusOK); err != nil {
		return nil, fmt.Errorf("get %s: %w", key, err)
	}
	var v Variable
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return nil, fmt.Errorf("decode %s: %w", key, err)
	}
	return &v, nil
}

// createVar creates a new CI/CD variable in the target project.
func (c *gitlabClient) createVar(ctx context.Context, project string, v Variable) error {
	b, _ := json.Marshal(v)
	path := fmt.Sprintf("/api/v4/projects/%s/variables", url.PathEscape(project))
	resp, err := c.do(ctx, http.MethodPost, path, b)
	if err != nil {
		return fmt.Errorf("create %s: %w", v.Key, err)
	}
	defer resp.Body.Close()
	if err := checkStatus(resp, http.StatusCreated); err != nil {
		return fmt.Errorf("create %s: %w", v.Key, err)
	}
	return nil
}

// updateVar replaces an existing CI/CD variable via PUT.
func (c *gitlabClient) updateVar(ctx context.Context, project string, v Variable) error {
	b, _ := json.Marshal(v)
	path := fmt.Sprintf("/api/v4/projects/%s/variables/%s",
		url.PathEscape(project), url.PathEscape(v.Key))
	resp, err := c.do(ctx, http.MethodPut, path, b)
	if err != nil {
		return fmt.Errorf("update %s: %w", v.Key, err)
	}
	defer resp.Body.Close()
	if err := checkStatus(resp, http.StatusOK); err != nil {
		return fmt.Errorf("update %s: %w", v.Key, err)
	}
	return nil
}

// resolveEnv reads GITLAB_TOKEN and GITLAB_URL from the environment.
// Exits if the required token is missing.
func resolveEnv() (token, baseURL string) {
	token = os.Getenv("GITLAB_TOKEN")
	if token == "" {
		fmt.Fprintln(os.Stderr, "error: GITLAB_TOKEN environment variable is required")
		os.Exit(1)
	}
	baseURL = os.Getenv("GITLAB_URL")
	if baseURL == "" {
		baseURL = "https://gitlab.com"
	}
	return
}

// die prints a formatted error and exits with code 1.
// Calling with a nil error is a no-op.
func die(err error, context string) {
	if err == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "error [%s]: %v\n", context, err)
	os.Exit(1)
}

// runCopy copies CI/CD variables from one project to another.
func runCopy(args []string) {
	fs := flag.NewFlagSet("copy", flag.ExitOnError)
	source    := fs.String("source", "", "source project ID or URL-encoded path (required)")
	target    := fs.String("target", "", "target project ID or URL-encoded path (required)")
	varsPath  := fs.String("vars-file", "", "JSON file listing variable keys to copy (default: copy all)")
	dryRun    := fs.Bool("dry-run", false, "preview what would be copied without making changes")
	overwrite := fs.Bool("overwrite", false, "update variables that already exist in target (default: skip)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: gitlab-var-sync copy [flags]")
		fmt.Fprintln(os.Stderr, "\nFlags:")
		fs.PrintDefaults()
		fmt.Fprintln(os.Stderr, "\nExamples:")
		fmt.Fprintln(os.Stderr, "  # Copy all variables")
		fmt.Fprintln(os.Stderr, "  gitlab-var-sync copy --source 12577552 --target 12929296")
		fmt.Fprintln(os.Stderr, "\n  # Dry-run with a key list")
		fmt.Fprintln(os.Stderr, "  gitlab-var-sync copy --source 12577552 --target 12929296 --vars-file variables.json --dry-run")
	}
	_ = fs.Parse(args)

	if *source == "" || *target == "" {
		fmt.Fprintln(os.Stderr, "error: --source and --target are required")
		fs.Usage()
		os.Exit(1)
	}

	token, baseURL := resolveEnv()
	ctx, cancel := context.WithTimeout(context.Background(), copyTimeout)
	defer cancel()
	c := newClient(baseURL, token)

	// Collect the variables to copy from the source project.
	var vars []Variable
	if *varsPath != "" {
		// Key-list mode: read keys from file, fetch each individually to preserve metadata.
		f, err := os.Open(*varsPath)
		die(err, "open vars-file")
		defer f.Close()
		var vf varsFile
		die(json.NewDecoder(f).Decode(&vf), "parse vars-file")
		for _, entry := range vf.Variables {
			v, err := c.getVar(ctx, *source, entry.Key)
			die(err, "fetch variable "+entry.Key)
			vars = append(vars, *v)
		}
	} else {
		// Auto-discover mode: copy every variable from the source project.
		var err error
		vars, err = c.listVars(ctx, *source)
		die(err, "list source variables")
	}

	fmt.Printf("Syncing %d variable(s) from project %s → %s", len(vars), *source, *target)
	if *dryRun {
		fmt.Print(" [dry-run]")
	}
	fmt.Println()

	// Build a set of keys that already exist in the target to detect conflicts.
	targetVars, err := c.listVars(ctx, *target)
	die(err, "list target variables")
	existing := make(map[string]bool, len(targetVars))
	for _, v := range targetVars {
		existing[v.Key] = true
	}

	var copied, skipped, failed int
	for _, v := range vars {
		if existing[v.Key] {
			if !*overwrite {
				fmt.Printf("  SKIP    %s  (exists — use --overwrite to update)\n", v.Key)
				skipped++
				continue
			}
			if *dryRun {
				fmt.Printf("  UPDATE  %s  [dry-run]\n", v.Key)
				copied++
				continue
			}
			if err := c.updateVar(ctx, *target, v); err != nil {
				fmt.Fprintf(os.Stderr, "  ERROR   %s: %v\n", v.Key, err)
				failed++
				continue
			}
			fmt.Printf("  UPDATED %s\n", v.Key)
			copied++
			continue
		}

		if *dryRun {
			fmt.Printf("  CREATE  %s  [dry-run]\n", v.Key)
			copied++
			continue
		}
		if err := c.createVar(ctx, *target, v); err != nil {
			fmt.Fprintf(os.Stderr, "  ERROR   %s: %v\n", v.Key, err)
			failed++
			continue
		}
		fmt.Printf("  CREATED %s\n", v.Key)
		copied++
	}

	fmt.Printf("\nDone  copied=%d  skipped=%d  failed=%d\n", copied, skipped, failed)
	if failed > 0 {
		os.Exit(1)
	}
}

// runList prints all CI/CD variables for a project in a formatted table.
func runList(args []string) {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	project := fs.String("project", "", "project ID or URL-encoded path (required)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: gitlab-var-sync list [flags]")
		fmt.Fprintln(os.Stderr, "\nFlags:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	if *project == "" {
		fmt.Fprintln(os.Stderr, "error: --project is required")
		fs.Usage()
		os.Exit(1)
	}

	token, baseURL := resolveEnv()
	ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
	defer cancel()
	c := newClient(baseURL, token)

	vars, err := c.listVars(ctx, *project)
	die(err, "list variables")

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "KEY\tTYPE\tPROTECTED\tMASKED\tSCOPE")
	fmt.Fprintln(w, "---\t----\t---------\t------\t-----")
	for _, v := range vars {
		fmt.Fprintf(w, "%s\t%s\t%v\t%v\t%s\n",
			v.Key, v.VariableType, v.Protected, v.Masked, v.EnvironmentScope)
	}
	_ = w.Flush()
	fmt.Printf("\n%d variable(s)\n", len(vars))
}

// runExport dumps all CI/CD variables from a project to JSON.
func runExport(args []string) {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	project  := fs.String("project", "", "project ID or URL-encoded path (required)")
	output   := fs.String("output", "", "output file path (default: stdout)")
	keysOnly := fs.Bool("keys-only", false, "export only variable keys without values (safe for version control)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: gitlab-var-sync export [flags]")
		fmt.Fprintln(os.Stderr, "\nFlags:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	if *project == "" {
		fmt.Fprintln(os.Stderr, "error: --project is required")
		fs.Usage()
		os.Exit(1)
	}

	token, baseURL := resolveEnv()
	ctx, cancel := context.WithTimeout(context.Background(), apiTimeout)
	defer cancel()
	c := newClient(baseURL, token)

	vars, err := c.listVars(ctx, *project)
	die(err, "list variables")

	var data []byte
	if *keysOnly {
		// Keys-only format is compatible with --vars-file input.
		type entry struct {
			Key string `json:"key"`
		}
		type keysOutput struct {
			Variables []entry `json:"variables"`
		}
		out := keysOutput{Variables: make([]entry, len(vars))}
		for i, v := range vars {
			out.Variables[i] = entry{Key: v.Key}
		}
		data, _ = json.MarshalIndent(out, "", "  ")
	} else {
		data, _ = json.MarshalIndent(vars, "", "  ")
	}

	if *output == "" {
		fmt.Println(string(data))
		return
	}
	die(os.WriteFile(*output, data, 0600), "write output file")
	fmt.Printf("Exported %d variable(s) to %s\n", len(vars), *output)
}

func usage() {
	fmt.Fprint(os.Stderr, `gitlab-var-sync — GitLab CI/CD variable management tool

Usage:
  gitlab-var-sync <command> [flags]

Commands:
  copy     Copy CI/CD variables from one project to another
  list     List CI/CD variables in a project
  export   Export CI/CD variables to JSON
  version  Show version

Environment variables:
  GITLAB_TOKEN   Personal access token with api scope (required)
  GITLAB_URL     GitLab instance URL (default: https://gitlab.com)

Run 'gitlab-var-sync <command> --help' for command-specific flags.
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "copy":
		runCopy(os.Args[2:])
	case "list":
		runList(os.Args[2:])
	case "export":
		runExport(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Printf("gitlab-var-sync v%s\n", version)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %q\n\n", os.Args[1])
		usage()
		os.Exit(1)
	}
}
