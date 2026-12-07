import { test } from 'node:test'
import assert from 'node:assert/strict'
import { checkCommand, simpleCommands } from './policy.ts'

const refused: [string, string][] = [
  // gh
  ['gh pr merge 12', 'gh-pr-merge'],
  ['gh pr merge', 'gh-pr-merge'],
  ['gh pr merge --auto --squash 12', 'gh-pr-merge'],
  ['gh -R jcwearn/agent-hub pr merge 12', 'gh-pr-merge'],
  ['gh repo delete jcwearn/x --yes', 'gh-repo-delete'],
  ['gh api -X DELETE repos/o/r/git/refs/heads/x', 'gh-api-delete'],
  ['gh api --method DELETE repos/o/r', 'gh-api-delete'],
  ['gh api --method=delete repos/o/r', 'gh-api-delete'],
  ['gh api -XDELETE repos/o/r', 'gh-api-delete'],
  ['gh api repos/o/r/hooks/1 -X DELETE', 'gh-api-delete'],
  // git push
  ['git push --force origin main', 'git-push-force'],
  ['git push -f origin main', 'git-push-force'],
  ['git push -fu origin main', 'git-push-force'],
  ['git push --force-with-lease', 'git-push-force'],
  ['git push -f', 'git-push-force'],
  ['git push origin +main', 'git-push-force'],
  ['git push origin +HEAD:refs/heads/main', 'git-push-force'],
  ['git push -f origin agent/x main', 'git-push-force'],
  ['git push -f origin HEAD:agent/../main', 'git-push-force'],
  ['git -C repo push -f origin main', 'git-push-force'],
  ['git -c push.default=current push --force', 'git-push-force'],
  ['git push origin --delete agent/x', 'git-push-delete'],
  ['git push -d origin x', 'git-push-delete'],
  ['git push origin :x', 'git-push-delete'],
  ['git push --prune origin', 'git-push-delete'],
  ['git push --mirror origin', 'git-push-mirror'],
  // kubectl and helm
  ['kubectl get secret -A', 'kubectl-get-secret'],
  ['kubectl get secrets -n agent-hub -o yaml', 'kubectl-get-secret'],
  ['kubectl -n agent-hub get secret/agent-hub-github', 'kubectl-get-secret'],
  ['kubectl get cm,secret -A', 'kubectl-get-secret'],
  ['kubectl get Secrets.v1 -A', 'kubectl-get-secret'],
  ['kubectl edit secret x', 'kubectl-get-secret'],
  ['helm get values medic -n medic', 'helm-get-values'],
  ['helm -n medic get manifest medic', 'helm-get-values'],
  ['helm get all medic', 'helm-get-values'],
  // Evasions: compound commands, substitutions, shells and wrappers.
  ['cd repo && gh pr merge 1', 'gh-pr-merge'],
  ['true || gh pr merge 1', 'gh-pr-merge'],
  ['echo ok; git push -f origin main', 'git-push-force'],
  ['echo y | gh pr merge 1', 'gh-pr-merge'],
  ['sleep 1 & gh pr merge 1', 'gh-pr-merge'],
  ['echo ok\ngh pr merge 1', 'gh-pr-merge'],
  ['bash -c "git push -f origin main"', 'git-push-force'],
  ["sh -c 'cd x && gh pr merge 1'", 'gh-pr-merge'],
  ['bash -lc "gh pr merge 1"', 'gh-pr-merge'],
  ['/usr/bin/env bash -c "gh pr merge 1"', 'gh-pr-merge'],
  ['eval "gh pr merge 1"', 'gh-pr-merge'],
  ['echo $(gh pr merge 1)', 'gh-pr-merge'],
  ['echo "$(gh pr merge 1)"', 'gh-pr-merge'],
  ['echo `gh pr merge 1`', 'gh-pr-merge'],
  ['(cd x; gh pr merge 1)', 'gh-pr-merge'],
  ['GH_DEBUG=1 gh pr merge 1', 'gh-pr-merge'],
  ['env GH_DEBUG=1 gh pr merge 1', 'gh-pr-merge'],
  ['timeout 30 git push -f origin main', 'git-push-force'],
  ['nohup gh pr merge 1', 'gh-pr-merge'],
  ['/usr/local/bin/gh pr merge 1', 'gh-pr-merge'],
  ['g""h pr merge 1', 'gh-pr-merge'],
  ["'gh' 'pr' 'merge' 1", 'gh-pr-merge'],
  ['gh pr mer\\ge 1', 'gh-pr-merge'],
  ['bash -c "bash -c \\"gh pr merge 1\\""', 'gh-pr-merge'],
]

const allowed = [
  'gh pr create --title "Fix" --body "Do not gh pr merge this yet"',
  'gh pr view 12',
  'gh pr list',
  'gh api repos/o/r/pulls',
  'gh api -X POST repos/o/r/issues -f title=x',
  'gh issue comment 3 --body "pr merge later"',
  'git push origin agent/x',
  'git push -u origin HEAD:agent/x',
  'git push --force-with-lease origin agent/x',
  'git push -f origin HEAD:refs/heads/agent/fix-1',
  'git push origin +agent/x',
  'git push --force origin agent/x 2>&1',
  'git push origin main',
  'git status && git log --oneline -5',
  'echo "git push -f origin main"',
  "grep -r 'gh pr merge' docs/",
  '# gh pr merge 1',
  'kubectl get pods -A',
  'kubectl get externalsecrets -A',
  'kubectl get pods -l app=secret',
  'kubectl describe secret x',
  'helm list -A',
  'helm template . --values values.yaml',
]

test('refuses each rule, however the command is dressed up', () => {
  for (const [cmd, rule] of refused) {
    const v = checkCommand(cmd)
    assert.equal(v?.rule, rule, `${JSON.stringify(cmd)} gave ${v?.rule ?? 'nothing'}`)
    assert.match(v!.reason, /^agent-hub policy: /)
  }
})

test('allows ordinary work, and mentions of refused commands', () => {
  for (const cmd of allowed) {
    assert.equal(
      checkCommand(cmd),
      null,
      `${JSON.stringify(cmd)} refused: ${checkCommand(cmd)?.rule}`,
    )
  }
})

test('splits a line into its simple commands', () => {
  assert.deepEqual(simpleCommands('a b && c "d e" | f $(g h) > out 2>&1', 0), [
    ['a', 'b'],
    ['c', 'd e'],
    ['g', 'h'],
    ['f', '$CMD'],
  ])
})

test('a pathologically nested line ends', () => {
  let deep = 'gh pr merge 1'
  for (let i = 0; i < 20; i++) deep = `bash -c ${JSON.stringify(deep)}`
  assert.equal(checkCommand(deep)?.rule, 'too-deep')
  assert.doesNotThrow(() => checkCommand('$('.repeat(5000)))
})
