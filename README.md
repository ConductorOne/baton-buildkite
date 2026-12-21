![Baton Logo](./baton-logo.png)

# `baton-buildkite` [![Go Reference](https://pkg.go.dev/badge/github.com/conductorone/baton-buildkite.svg)](https://pkg.go.dev/github.com/conductorone/baton-buildkite) ![ci](https://github.com/conductorone/baton-buildkite/actions/workflows/ci.yaml/badge.svg)

`baton-buildkite` is a connector for Buildkite built using the [Baton SDK](https://github.com/conductorone/baton-sdk). It syncs users, teams, and (optionally) organization API access tokens from your Buildkite organization into ConductorOne for access reviews and just-in-time access requests.

Check out [Baton](https://github.com/conductorone/baton-sdk) to learn more about the project in general.

# Getting Started

## brew

```bash
brew install conductorone/baton/baton conductorone/baton/baton-buildkite

BATON_API_TOKEN=your-buildkite-api-token BATON_ORGANIZATION=your-org-slug baton-buildkite
baton resources
```

## docker

```bash
docker run --rm -v $(pwd):/out -e BATON_API_TOKEN=your-buildkite-api-token -e BATON_ORGANIZATION=your-org-slug public.ecr.aws/conductorone/baton-buildkite:latest -f "/out/sync.c1z"
```

## source

```bash
git clone --depth 1 https://github.com/ConductorOne/baton-sdk && (cd baton-sdk && go install ./cmd/baton)
go install github.com/conductorone/baton-buildkite/cmd/baton-buildkite@main

BATON_API_TOKEN=your-buildkite-api-token BATON_ORGANIZATION=your-org-slug baton-buildkite

baton resources
```

# Data Model

`baton-buildkite` will pull down information about the following resources:
- Users
- Teams
- API Access Tokens (`api_access_token`, opt-in via ConductorOne resource-type sync settings, read-only)

# Required Token Permissions

For syncing users and teams (default):
- **Organization Access**: target organization
- **REST API Scopes**: `read_teams`, `read_organizations`, `read_user`

For also syncing organization API access tokens (`api_access_token`):
- **GraphQL API** access (**Read-only** is sufficient; **Full access** also works)
- **Organization Administrator** privileges in Buildkite (required to audit organization API access tokens)
- Buildkite also defines the `read_organization_api_access_tokens` scope for scoped/workload identity tokens.

`api_access_token` carries `&v2.OptInRequired{}`, so ConductorOne excludes it by default until explicitly enabled in resource-type sync settings; existing REST-only deployments continue syncing users and teams without GraphQL access. When running the standalone CLI with a REST-only token, pass `--sync-resource-types user,team`.

# Contributing, Support and Issues

We started Baton because we were tired of taking screenshots and manually
building spreadsheets. We welcome contributions, and ideas, no matter how
small&mdash;our goal is to make identity and permissions sprawl less painful for
everyone. If you have questions, problems, or ideas: Please open a GitHub Issue!

See [CONTRIBUTING.md](https://github.com/ConductorOne/baton/blob/main/CONTRIBUTING.md) for more details.

# `baton-buildkite` Command Line Usage

```
baton-buildkite

Usage:
  baton-buildkite [flags]
  baton-buildkite [command]

Available Commands:
  capabilities       Get connector capabilities
  completion         Generate the autocompletion script for the specified shell
  help               Help about any command

Flags:
      --client-id string             The client ID used to authenticate with ConductorOne ($BATON_CLIENT_ID)
      --client-secret string         The client secret used to authenticate with ConductorOne ($BATON_CLIENT_SECRET)
  -f, --file string                  The path to the c1z file to sync with ($BATON_FILE) (default "sync.c1z")
  -h, --help                         help for baton-buildkite
      --log-format string            The output format for logs: json, console ($BATON_LOG_FORMAT) (default "json")
      --log-level string             The log level: debug, info, warn, error ($BATON_LOG_LEVEL) (default "info")
  -p, --provisioning                 This must be set in order for provisioning actions to be enabled ($BATON_PROVISIONING)
      --ticketing                    This must be set to enable ticketing support ($BATON_TICKETING)
  -v, --version                      version for baton-buildkite

Use "baton-buildkite [command] --help" for more information about a command.
```
