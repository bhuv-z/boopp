---
name: project-tools
description: This project's check commands (lint, types, tests), semgrep language configs, project-only tools and shared services. Load before building, testing, scanning or running anything in this project.
---

# Project tools

Fleet-wide MCP servers and web access are in `fleet-tools`. This file is owned by the project; `fleet-setup` fills it in and the kit never overwrites it.

## Languages

<!-- fleet-setup: one line per language, with the version the project declares and where. -->
- TODO (e.g. Python >=3.12, from `pyproject.toml` `requires-python`)

## Checks

<!-- fleet-setup: replace each line with the exact command, run from the project root. -->
- Lint: TODO
- Format check: TODO
- Types: TODO
- Unit tests: TODO
- Integration tests: TODO (note any shared service, port or database; such runs go one at a time, rule 11)

## Security scan

- semgrep configs: `p/default` + `p/owasp-top-ten` + TODO (language configs, e.g. `p/python`)

## Project-only tools and services

<!-- fleet-setup: list CLIs, local servers or data this project needs, and when agents may start them. Delete this section if there are none. -->
