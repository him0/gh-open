# gh-open

GitHub CLI Extension to quickly open GitHub Pull Request pages in your browser.

## Features

- Automatically detects the main remote (upstream, github, origin priority)
- Opens the existing pull request for the current branch, or the repository top page if none exists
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
- `--color[=WHEN]`: Control color output
  - `always`: Always colorize output
  - `never`: Never colorize output  
  - `auto`: Colorize output only when stdout is a terminal (default)
- `--list`: Open pull requests list instead of new PR page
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
2. Find the main remote (priority: upstream, github, origin)
3. Extract GitHub repository URL from remote
4. Generate appropriate GitHub URL:
   - Existing PR: `https://github.com/owner/repo/pull/123`
   - No PR: `https://github.com/owner/repo`
   - New PR (`--force-new`): `https://github.com/owner/repo/pull/new/branch`
   - PR list: `https://github.com/owner/repo/pulls`
5. Display the URL and open it in your default browser

### Example Output

```bash
$ gh open --verbose
https://github.com/owner/repo
$ open https://github.com/owner/repo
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

- Supports SSH and HTTPS GitHub remote URLs
- Automatically opens browser on macOS (open), Linux (xdg-open), and Windows (rundll32)
- Only works with GitHub repositories (github.com)

## License

MIT