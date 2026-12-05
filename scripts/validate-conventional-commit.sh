#!/usr/bin/env bash
#
# validate-conventional-commit.sh
#
# Validates that a commit message follows the Conventional Commits specification
# (https://www.conventionalcommits.org/).
#
# Expected format:
#   <type>[optional scope][!]: <description>
#
#   [optional body]
#
#   [optional footer(s)]
#
# Valid types: build, chore, ci, docs, feat, fix, perf, refactor, revert, style, test
#
# Usage:
#   ./scripts/validate-conventional-commit.sh <commit-msg-file>
#
# Exit codes:
#   0 - commit message is valid
#   1 - commit message is invalid (prints error to stderr)

set -euo pipefail

COMMIT_MSG_FILE="${1:?Missing commit message file argument}"

if [[ ! -f "$COMMIT_MSG_FILE" ]]; then
  echo "ERROR: Commit message file not found: $COMMIT_MSG_FILE" >&2
  exit 1
fi

# Strip comment lines (lines starting with #) that Git prepends, then take the
# first non-empty line as the commit subject.
MESSAGE="$(grep -v '^\s*#' "$COMMIT_MSG_FILE" | sed '/^[[:space:]]*$/d' | head -n 1)"

if [[ -z "$MESSAGE" ]]; then
  echo "ERROR: Commit message is empty." >&2
  exit 1
fi

# Conventional commit subject regex (ERE).
#   <type>[optional scope][!]: <description>
#   scope  : optional ( ... )
#   !      : optional breaking-change marker
COMMIT_REGEX='^(build|chore|ci|docs|feat|fix|perf|refactor|revert|style|test)(\([a-zA-Z0-9._-]+\))?!?: .+$'

if ! echo "$MESSAGE" | grep -Eq "$COMMIT_REGEX"; then
  cat >&2 <<EOF

ERROR: Commit message does not follow Conventional Commits format.

  Got: "$MESSAGE"

  Required format:
    <type>[optional scope][!]: <description>

  Valid types: build, chore, ci, docs, feat, fix, perf, refactor, revert, style, test

  Examples:
    feat: add user login endpoint
    fix(api): correct null pointer in checkout
    docs: update README setup instructions
    chore(deps): bump go module to v1.22
    perf!: redesign data pipeline for speed
    refactor(core)!: simplify telemetry ingestion

  See https://www.conventionalcommits.org/ for the full specification.

EOF
  exit 1
fi

echo "OK: Commit message follows Conventional Commits format."
exit 0
