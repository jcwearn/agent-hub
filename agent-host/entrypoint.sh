#!/bin/sh
# Prepares the session's home on the workspace PVC, then becomes agent-host.
set -eu

: "${GIT_BOT_NAME:?GIT_BOT_NAME must be set}"
: "${GIT_BOT_EMAIL:?GIT_BOT_EMAIL must be set}"
config_repo="${AGENT_CONFIG_REPO:-https://github.com/jcwearn/agent-config.git}"

mkdir -p "$HOME/.claude"

# The sandbox export squashes every user to root, so files on the PVC are
# owned by uid 0 and git refuses them as "dubious ownership" without this.
git config --global --replace-all safe.directory '*'
# Commits are the GitHub App's bot. agent-config's rules stop the agent from
# inventing an identity, so without one every commit fails.
git config --global user.name "$GIT_BOT_NAME"
git config --global user.email "$GIT_BOT_EMAIL"

# GitHub, through the controller's github-proxy. git rewrites the owner's
# repos from https://github.com/ to http://github.com/ and sends those through
# agent-host's forwarder on a loopback port, as its HTTP proxy; gh sends its
# API calls to the forwarder's unix socket. The forwarder adds the session
# token, so neither config holds one, and GH_TOKEN is only a placeholder.
# Remotes still read as github.com, which gh needs to find the repo. Other
# owners' repos are fetched directly and without credentials, as before. All
# of it is rewritten on every start, so the workspace never keeps stale
# settings.
git config --global --get-regexp '^url\.http://github\.com/' 2>/dev/null | while read -r key _; do
  git config --global --remove-section "${key%.insteadof}" 2>/dev/null || true
done
git config --global --unset-all http.http://github.com/.proxy 2>/dev/null || true
mkdir -p "$HOME/.config/gh"
if [ -n "${GITHUB_PROXY_URL:-}" ]; then
  : "${GITHUB_OWNER:?GITHUB_OWNER must be set with GITHUB_PROXY_URL}"
  for from in "https://github.com/$GITHUB_OWNER/" "git@github.com:$GITHUB_OWNER/" "ssh://git@github.com/$GITHUB_OWNER/"; do
    git config --global --add "url.http://github.com/$GITHUB_OWNER/.insteadOf" "$from"
  done
  git config --global http.http://github.com/.proxy "http://127.0.0.1:${GIT_PROXY_PORT:-7071}"
  printf 'git_protocol: https\nprompt: disabled\nhttp_unix_socket: %s\n' "${GH_SOCKET:-/tmp/gh.sock}" \
    > "$HOME/.config/gh/config.yml"
else
  printf 'git_protocol: https\nprompt: disabled\n' > "$HOME/.config/gh/config.yml"
fi
export GH_TOKEN=agent-hub-proxy GH_NO_UPDATE_NOTIFIER=1

# Shared rules, skills and settings, at agent-config's main HEAD. A local copy
# is a mirror, never edited, so it is reset rather than merged. If GitHub is
# unreachable, an existing copy is used as it is; a first start without one
# fails. It is a public repo, fetched straight from GitHub without the global
# config, whose proxy setting points at a forwarder that is not running yet.
direct() { GIT_CONFIG_GLOBAL=/dev/null git -c safe.directory='*' "$@"; }
if [ -d "$HOME/.agent-config/.git" ]; then
  if direct -C "$HOME/.agent-config" fetch --quiet --depth 1 origin main; then
    direct -C "$HOME/.agent-config" reset --quiet --hard FETCH_HEAD
  else
    echo "entrypoint: could not update agent-config; using the copy on the workspace" >&2
  fi
else
  direct clone --quiet --depth 1 "$config_repo" "$HOME/.agent-config"
fi
for item in skills rules settings.json; do
  ln -sfn "$HOME/.agent-config/$item" "$HOME/.claude/$item"
done

exec node /opt/agent-host/src/main.ts
