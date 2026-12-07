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

# Shared rules, skills and settings, at agent-config's main HEAD. A local copy
# is a mirror, never edited, so it is reset rather than merged. If GitHub is
# unreachable, an existing copy is used as it is; a first start without one
# fails.
if [ -d "$HOME/.agent-config/.git" ]; then
  if git -C "$HOME/.agent-config" fetch --quiet --depth 1 origin main; then
    git -C "$HOME/.agent-config" reset --quiet --hard FETCH_HEAD
  else
    echo "entrypoint: could not update agent-config; using the copy on the workspace" >&2
  fi
else
  git clone --quiet --depth 1 "$config_repo" "$HOME/.agent-config"
fi
for item in skills rules settings.json; do
  ln -sfn "$HOME/.agent-config/$item" "$HOME/.claude/$item"
done

exec node /opt/agent-host/src/main.ts
