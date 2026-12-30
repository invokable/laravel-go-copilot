#!/usr/bin/env sh
set -eu
# Adapted from laravel/go (MIT): .agents/skills/writing-laravel-go-apps/scripts/docs-path.sh

go list -m -f '{{.Dir}}/docs' go.laravel.com
