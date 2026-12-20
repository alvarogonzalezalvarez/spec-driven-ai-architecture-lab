---
description: Run the independent reviewer on the branch diff and uncommitted changes, or on given paths
argument-hint: "[paths...] (default: branch changes against origin/main plus uncommitted changes)"
allowed-tools: Bash(git status --short) Bash(git log --oneline origin/main..HEAD) Bash(git diff origin/main...HEAD) Bash(git diff HEAD) Bash(git diff --name-only origin/main...HEAD)
---
Use the `reviewer` subagent.

Context:
- Branch status: !`git status --short`
- Commits ahead of main: !`git log --oneline origin/main..HEAD`
- Committed diff against main: !`git diff origin/main...HEAD`
- Uncommitted changes to tracked files, staged and unstaged: !`git diff HEAD`

New untracked files appear only in the branch status above; ask the reviewer to read them directly.

If `$ARGUMENTS` is empty, ask the reviewer to review the whole diff above. Otherwise ask it to review only these paths: $ARGUMENTS. If the diff is very large, pass the list of changed files and let the reviewer read them. Return the reviewer's report unchanged, then add at most three lines of your own on what to fix first. Do not edit any file unless the user asks.