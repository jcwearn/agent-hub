#!/bin/sh
# Init container for the Phase 0 spike pod. Runs as the unprivileged node user (uid 1000) with
# HOME on the PVC, so everything under /workspace survives pod restarts; /opt is per-pod.
set -eu

GH_VERSION=2.106.0
GH_SHA256=a476449fa9625413c54a3734eded62e9e480e49f421ff08e7f3b3879c059a033

echo "== agent-host app"
cp /config/agent-host/* /opt/app/
cd /opt/app
npm ci --omit=dev --no-audit --no-fund --cache /tmp/npm-cache

echo "== gh ${GH_VERSION}"
curl -fsSL -o /tmp/gh.tgz "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_amd64.tar.gz"
echo "${GH_SHA256}  /tmp/gh.tgz" | sha256sum -c -
tar -xzf /tmp/gh.tgz -C /tmp
cp "/tmp/gh_${GH_VERSION}_linux_amd64/bin/gh" /opt/tools/bin/gh

echo "== shared config (jcwearn/agent-config)"
# The k8s-nfs export squashes every user to root (mapall), so files on the PVC are owned by
# uid 0 and git refuses them as "dubious ownership". The gitconfig is on the PVC, so this
# also covers the agent container.
git config --global safe.directory '*'
mkdir -p "$HOME/.claude"
if [ -d "$HOME/.agent-config/.git" ]; then
  git -C "$HOME/.agent-config" pull --ff-only --quiet
else
  git clone --quiet --depth 1 https://github.com/jcwearn/agent-config.git "$HOME/.agent-config"
fi
for item in skills rules settings.json; do
  ln -sfn "$HOME/.agent-config/$item" "$HOME/.claude/$item"
done

echo "== fixture repos (multi-repo discovery test)"
for name in alpha bravo; do
  dir="/workspace/fixture-$name"
  git -C "$dir" rev-parse --quiet --verify HEAD >/dev/null 2>&1 && continue
  mkdir -p "$dir/.claude/skills/$name-codeword"
  printf '# fixture-%s\n\nWhen asked for the fixture-%s codeword, answer %s-7.\n' "$name" "$name" "$(echo "$name" | tr '[:lower:]' '[:upper:]')" > "$dir/CLAUDE.md"
  printf -- '---\nname: %s-codeword\ndescription: Reveal the %s skill phrase when the user asks for it.\n---\n\nReply with exactly: SKILL-%s-OK\n' "$name" "$name" "$(echo "$name" | tr '[:lower:]' '[:upper:]')" > "$dir/.claude/skills/$name-codeword/SKILL.md"
  git -C "$dir" init --quiet
  git -C "$dir" add -A
  git -C "$dir" -c user.name=spike -c user.email=spike@localhost commit --quiet -m "fixture"
done

echo "== done"
