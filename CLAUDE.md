# agent-hub

The plan and its progress live in `docs/plans/agent-hub/`. Read both before starting a step.

## Reviewing a plan before ExitPlanMode

When a plan gates, classifies, refuses or approves anything (a policy rule, a permission, a secret check, a proxy rule), add an adversarial pass before submitting it:

- List every input the agent itself controls (file contents, paths, branch names, tool arguments, anything it wrote to the repo) and say how each could be shaped to get past the gate. Treat each as chosen by an adversary.
- A rule that only applies in some cases (one folder, one kind, one prefix) must fail closed outside them. Say what happens to the cases the rule skips.
- Check every convention the plan relies on (where files live, naming, prefixes) against the whole repo it describes, not one folder or example.

Then start a fresh review subagent (the general-purpose agent) that sees only the plan text and the repo, not this conversation. Ask it where the plan is wrong, where a gate can be bypassed, and which convention it gets wrong for the repo. It runs in the same session, so it reads the same checkouts and stays read-only in plan mode.

Put the findings from both passes in the plan, with how each is handled.

## Public repo

No real domains, IPs or tailnet names anywhere, including docs. Use `${DOMAIN}`-style placeholders and made-up fixtures.
