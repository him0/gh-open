<p align="center"><img src="assets/banner.svg" alt="gh open: your branch's pull request, in one command" width="100%"></p>

# gh-open

GitHub CLI Extension to quickly open GitHub Pull Request pages in your browser.

## Features

- Uses the same repository as `gh`: `GH_REPO`, then `gh repo set-default`, then the upstream, github and origin remotes
- Opens the open pull request for the current branch, including one from a fork, or the repository top page if none exists
- Can force the new pull request page with `--force-new` flag
- Can open pull requests list page with `--list` flag
- Automatically opens browser on supported platforms (macOS, Linux, Windows)
- Colored output for better visibility
- Verbose logging support to see commands being executed

## Installation

```bash
gh extension install him0/gh-open
```

### Upgrade

```bash
gh extension upgrade gh-open
```

## Usage

```bash
gh open [options]
```

### Options

- `--verbose`: Show commands being executed
- `--color=WHEN`: Control color output
  - `always`: Always colorize output
  - `never`: Never colorize output  
  - `auto`: Colorize output only when stdout is a terminal (default)
- `--list`: Open the pull requests list
- `--force-new`: Open new PR page even if an existing PR exists

### Examples

```bash
# Open the PR for current branch (or the repository top page if there is no PR)
gh open

# Open new pull request page for current branch
gh open --force-new

# Open pull requests list
gh open --list

# Open with verbose output
gh open --verbose

# Open with color control
gh open --color=always
gh open --color=never

# Combine options
gh open --list --verbose --color=never
```

This will:
1. Check if the current directory is a git repository
2. Find the repository in the same way as `gh`
3. Look up the pull request with `gh pr view`
4. Generate appropriate GitHub URL:
   - Existing PR: `https://github.com/owner/repo/pull/123`
   - No PR: `https://github.com/owner/repo`
   - New PR (`--force-new`): `https://github.com/owner/repo/pull/new/branch`, where `owner/repo` is the repository the branch is pushed to
   - PR list: `https://github.com/owner/repo/pulls`
5. Display the URL and open it in your default browser

### Example Output

```bash
$ gh open --verbose
$ gh pr view --json number,url,state
https://github.com/owner/repo
$ Opening in browser https://github.com/owner/repo
```

```bash
$ gh open --list
https://github.com/owner/repo/pulls
```

## Requirements

- [GitHub CLI](https://cli.github.com/) (gh) must be installed and authenticated
- Git must be installed
- The current directory must be a git repository with GitHub remotes
- Browser must be available for automatic opening (optional)

## Notes

- Supports SSH (including host aliases) and HTTPS GitHub remote URLs
- Opens the browser set in `GH_BROWSER`, `gh config set browser` or `BROWSER`, or else the default browser. If that fails, a warning is printed and the exit status stays 0
- Works with github.com and with GitHub Enterprise hosts that `gh` is logged in to
- On a detached HEAD, the repository top page is opened
- If the pull request lookup fails, a warning is printed and the repository top page is opened

## License

MIT