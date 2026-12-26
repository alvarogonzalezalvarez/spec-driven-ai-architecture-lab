@AGENTS.md

## Claude Code specifics
- Claude Code is the primary agent runner for this lab; the rules in AGENTS.md apply to every agent.
- Use Plan Mode for non-trivial work, except for `/review`.
- Keep `/sandbox` enabled; permissions and hooks live in `.claude/settings.json`.
- Custom commands live in `.claude/commands/`; skills, when added, go in `.claude/skills/`.
- Fetch `origin` first, since `/review` compares against `origin/main`. Run `/review` before each commit and before opening a PR, in the default permission mode so the report comes back as is. It launches the read-only `reviewer` subagent, whose criteria live in `docs/review-checklist.md`. CodeRabbit reviews the PR (`.coderabbit.yaml`) when the user asks for it, once CI is green: the "Trigger review" box in its comment, or a comment `@coderabbitai review`. Treat all findings as input, not as approval: only the user approves specs and merges.
- Run `mise run test`, `mise run test:integration` and `docker` commands as simple commands, without `&&`, pipes, redirects or a `cd` prefix: a compound form is not covered by `sandbox.excludedCommands`, stays inside the sandbox and fails with `permission denied` on the Docker socket (spec 01, question 8).
- Start Claude Code from the repository root.
- The sandbox does not allow toolchain downloads; ask the user to run `mise install`.
