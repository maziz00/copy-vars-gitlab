# gitlab-var-sync

[![Go 1.22+](https://img.shields.io/badge/Go-1.22+-00ADD8?style=flat&logo=go)](https://golang.org/dl/)
[![GitLab API v4](https://img.shields.io/badge/GitLab_API-v4-FC6D26?style=flat&logo=gitlab)](https://docs.gitlab.com/ee/api/project_level_variables.html)
[![Zero Dependencies](https://img.shields.io/badge/dependencies-zero-brightgreen?style=flat)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

> Copy, list, and export GitLab CI/CD variables across projects — with dry-run, auto-discovery, and full metadata preservation.

---

## The Problem

In my 12 years running enterprise CI/CD across the UAE and Egypt, the most painful moment is spinning up project number two.

You have a template project with 47 carefully configured CI/CD variables — GCP service account keys split across `_DEV`, `_QA`, `_STAGING`, `_PROD` scopes, masked database credentials, protected deployment tokens. The new microservice needs all of them. GitLab's UI gives you one input field at a time.

I first wrote the prototype of this tool in 2019 to stop a client's DevOps team from spending four hours copy-pasting variables every time they onboarded a new service. The original was a quick 100-line script. This is the production version — zero external dependencies, proper pagination, dry-run mode, and full variable metadata preservation (protected, masked, environment scope).

---

## Features

- **Auto-discover** — copies every variable from a project without a key list
- **Key-list mode** — supply a `variables.json` to copy a specific subset
- **Full metadata** — preserves `variable_type`, `protected`, `masked`, `raw`, and `environment_scope`
- **Conflict detection** — skips existing variables by default; `--overwrite` to update
- **Dry-run** — preview exactly what would be created or updated before touching production
- **Pagination** — handles projects with >100 variables correctly
- **Export** — dump variables to JSON for backup or audit (`--keys-only` for safe version control)
- **Self-hosted GitLab** — set `GITLAB_URL` to point at your instance
- **Zero external dependencies** — pure Go standard library, single binary

---

## Architecture

```mermaid
sequenceDiagram
    participant Dev as Developer
    participant CLI as gitlab-var-sync
    participant Src as Source Project (GitLab API)
    participant Tgt as Target Project (GitLab API)

    Dev->>CLI: copy --source 123 --target 456
    CLI->>Src: GET /projects/123/variables?per_page=100&page=1
    Src-->>CLI: [Variable batch, paginated]
    CLI->>Tgt: GET /projects/456/variables (conflict check)
    Tgt-->>CLI: [Existing variables]

    loop For each new variable
        CLI->>Tgt: POST /projects/456/variables (JSON body)
        Tgt-->>CLI: 201 Created
    end

    loop For each existing variable (with --overwrite)
        CLI->>Tgt: PUT /projects/456/variables/:key
        Tgt-->>CLI: 200 OK
    end

    CLI->>Dev: Done  copied=47  skipped=0  failed=0
```

---

## Installation

```bash
# Build from source
git clone https://github.com/maziz00/gitlab-var-sync.git
cd gitlab-var-sync
go build -o gitlab-var-sync .

# Or install directly
go install github.com/maziz00/gitlab-var-sync@latest
```

**Requirements:** Go 1.22+ · No other dependencies

---

## Authentication

gitlab-var-sync reads credentials from environment variables — never from command-line flags, so tokens don't appear in shell history or process lists.

| Variable | Required | Description |
|---|---|---|
| `GITLAB_TOKEN` | Yes | Personal access token with `api` scope |
| `GITLAB_URL` | No | GitLab instance URL (default: `https://gitlab.com`) |

```bash
# gitlab.com
export GITLAB_TOKEN=glpat-xxxxxxxxxxxxxxxxxxxx

# Self-hosted GitLab
export GITLAB_TOKEN=glpat-xxxxxxxxxxxxxxxxxxxx
export GITLAB_URL=https://gitlab.yourcompany.com
```

**Minimum token scope:** `api` (read + write on project variables)

---

## Commands

### `copy` — Sync variables between projects

```bash
gitlab-var-sync copy [flags]

Flags:
  --source      Source project ID or URL-encoded path (required)
  --target      Target project ID or URL-encoded path (required)
  --vars-file   JSON file with variable keys to copy (default: copy all)
  --dry-run     Preview without making any changes
  --overwrite   Update variables that already exist in target
```

**Copy all variables (auto-discover):**
```bash
export GITLAB_TOKEN=glpat-xxxx
gitlab-var-sync copy --source 12577552 --target 12929296
```
```
Syncing 47 variable(s) from project 12577552 → 12929296
  CREATED GOOGLE_AUTH_URI_DEV
  CREATED GOOGLE_AUTH_URI_PROD
  CREATED GOOGLE_AUTH_URI_QA
  CREATED GOOGLE_AUTH_URI_STAGING
  CREATED GOOGLE_CLIENT_EMAIL_DEV
  ...
Done  copied=47  skipped=0  failed=0
```

**Copy a specific subset:**
```bash
gitlab-var-sync copy \
  --source 12577552 \
  --target 12929296 \
  --vars-file variables.json
```

**Dry-run before touching production:**
```bash
gitlab-var-sync copy \
  --source 12577552 \
  --target 12929296 \
  --overwrite \
  --dry-run
```
```
Syncing 47 variable(s) from project 12577552 → 12929296 [dry-run]
  CREATE  GOOGLE_AUTH_URI_DEV  [dry-run]
  SKIP    GOOGLE_DB_CREDENTIALS_PROD  (exists — use --overwrite to update)
  UPDATE  GOOGLE_CLUSTER_NAME_DEV  [dry-run]
  ...
Done  copied=45  skipped=1  failed=0
```

**Copy between groups using path notation:**
```bash
gitlab-var-sync copy \
  --source "mygroup%2Ftemplate-api" \
  --target "mygroup%2Fnew-service"
```

---

### `list` — Inspect variables in a project

```bash
gitlab-var-sync list --project <id>
```
```
KEY                              TYPE     PROTECTED  MASKED  SCOPE
---                              ----     ---------  ------  -----
GOOGLE_AUTH_URI_DEV              env_var  false      false   *
GOOGLE_CLIENT_EMAIL_PROD         env_var  true       false   production
GOOGLE_DB_CREDENTIALS_DEV        env_var  false      true    *
GOOGLE_PRIVATE_KEY_PROD          env_var  true       true    production
...

47 variable(s)
```

---

### `export` — Backup variables to JSON

```bash
# Export full variable data (values included)
gitlab-var-sync export --project 12577552 --output backup.json

# Export keys only — safe to commit to version control
gitlab-var-sync export --project 12577552 --keys-only --output variables.json
```

The `--keys-only` output is directly compatible with `copy --vars-file`:
```json
{
  "variables": [
    { "key": "GOOGLE_AUTH_URI_DEV" },
    { "key": "GOOGLE_AUTH_URI_PROD" }
  ]
}
```

---

## The `variables.json` Format

Use `export --keys-only` to generate this file automatically, or write it by hand:

```json
{
  "variables": [
    { "key": "GOOGLE_PROJECT_ID_DEV" },
    { "key": "GOOGLE_PROJECT_ID_PROD" },
    { "key": "GOOGLE_CLUSTER_NAME_DEV" }
  ]
}
```

Commit this file to your project repository — it documents which variables a project depends on without exposing their values.

---

## Why Not Just Use the GitLab UI?

| Approach | Variables | Time | Error Risk |
|---|---|---|---|
| GitLab UI (manual) | 47 | ~2 hours | High — typos, missed fields |
| `glab` CLI | 47 | Scripting required | Medium |
| **gitlab-var-sync** | 47 | ~3 seconds | None |

The GitLab UI also doesn't show you masked variable values — you'd have to pull them from a secrets manager separately. This tool copies them directly between projects via the API, preserving the `masked` and `protected` flags exactly.

---

## Development

```bash
# Build
go build -o gitlab-var-sync .

# Run without building
go run . list --project 12577552

# Vet and format
go vet ./...
gofmt -w .

# Build for all platforms
GOOS=linux  GOARCH=amd64 go build -o dist/gitlab-var-sync-linux-amd64 .
GOOS=darwin GOARCH=arm64 go build -o dist/gitlab-var-sync-darwin-arm64 .
```

---

## Use Cases

- **New microservice onboarding** — copy all variables from a template project
- **Environment promotion** — sync staging variables to production (with review)
- **Project migration** — move a project to a new namespace without losing CI/CD config
- **Disaster recovery** — restore CI/CD variables from a JSON backup
- **Compliance audit** — export variable metadata (without values) for review

---

## About Me

**Mohamed AbdelAziz** Senior DevOps Architect
12 years infrastructure engineering, build production grade GitLab CI/CD pipelines with GitOps, DevSecOps, Governesss in place.

- [LinkedIn](https://www.linkedin.com/in/maziz00/) | [Medium](https://medium.com/@maziz00) | [Upwork](https://www.upwork.com/freelancers/maziz00?s=1110580753140797440) | [Consulting](https://calendly.com/maziz00/devops)

---
