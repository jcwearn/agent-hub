#!/bin/sh
# Applies default-branch.json to the public registry repos (Phase 3, R1), with
# your own gh login. GitHub Free has no rulesets on private repos, so those
# rely on the github-proxy alone.
#
# The ruleset blocks deletion and force-pushes on the default branch and
# requires a PR to change it; the Repository admin role (you) may bypass.
# jackson-wearn and resume get it without the PR rule, because their
# workflows commit straight to main. Tags are not covered, so releases work.
#
# Idempotent: an existing ruleset of the same name is updated, not duplicated.
# Usage: apply.sh [--dry-run]
set -eu

owner=jcwearn
full="agent-hub alert-agent ansible-runner hivemind renovate-config workflows world-clock"
no_pr="jackson-wearn resume"
dir=$(dirname "$0")
dry=${1:-}

apply() {
  repo=$1 body=$2
  name=$(printf '%s' "$body" | jq -r .name)
  id=$(gh api "repos/$owner/$repo/rulesets" --jq ".[] | select(.name == \"$name\") | .id")
  if [ "$dry" = --dry-run ]; then
    echo "$owner/$repo: would ${id:+update ruleset $id}${id:-create the ruleset} ($(printf '%s' "$body" | jq -r '[.rules[].type] | join(", ")'))"
    return
  fi
  if [ -n "$id" ]; then
    printf '%s' "$body" | gh api -X PUT "repos/$owner/$repo/rulesets/$id" --input - --jq '"\(.id) updated"' | sed "s|^|$owner/$repo: |"
  else
    printf '%s' "$body" | gh api -X POST "repos/$owner/$repo/rulesets" --input - --jq '"\(.id) created"' | sed "s|^|$owner/$repo: |"
  fi
}

ruleset=$(cat "$dir/default-branch.json")
without_pr=$(printf '%s' "$ruleset" | jq 'del(.rules[] | select(.type == "pull_request"))')
for repo in $full; do apply "$repo" "$ruleset"; done
for repo in $no_pr; do apply "$repo" "$without_pr"; done
