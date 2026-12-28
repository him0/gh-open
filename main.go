package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cli/browser"
	"github.com/cli/go-gh/v2"
	"github.com/cli/go-gh/v2/pkg/auth"
	ghbrowser "github.com/cli/go-gh/v2/pkg/browser"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/cli/go-gh/v2/pkg/ssh"
	"github.com/mattn/go-isatty"
)

type PullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"`
}

var (
	green        = "\033[32m"
	lightGreen   = "\033[32;1m"
	red          = "\033[31m"
	lightRed     = "\033[31;1m"
	magenta      = "\033[35m"
	resetColor   = "\033[0m"
	verbose      bool
	colorFlag    string
	listFlag     bool
	forceNewFlag bool

	// osExit is replaced in tests to observe the exit code
	osExit = os.Exit
)

func main() {
	// Parse command line flags
	flag.BoolVar(&verbose, "verbose", false, "verbose output")
	flag.StringVar(&colorFlag, "color", "auto", "colorize output (always, never, auto)")
	flag.BoolVar(&listFlag, "list", false, "open the pull requests list")
	flag.BoolVar(&forceNewFlag, "force-new", false, "force open new PR page even if existing PR exists")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [options]\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "\nOptions:\n")
		fmt.Fprintf(os.Stderr, "  --verbose\n        verbose output\n")
		fmt.Fprintf(os.Stderr, "  --color string\n        colorize output (always, never, auto) (default \"auto\")\n")
		fmt.Fprintf(os.Stderr, "  --list\n        open the pull requests list\n")
		fmt.Fprintf(os.Stderr, "  --force-new\n        force open new PR page even if existing PR exists\n")
	}
	flag.Parse()
	if !slices.Contains([]string{"always", "never", "auto"}, colorFlag) {
		fmt.Fprintf(os.Stderr, "invalid value %q for --color: use always, never or auto\n", colorFlag)
		osExit(2)
	}

	// Set up color output
	colorize := colorizeOutput()
	if !colorize {
		green = ""
		lightGreen = ""
		red = ""
		lightRed = ""
		magenta = ""
		resetColor = ""
	}

	// Check if current directory is a git repository
	if err := checkGitRepo(); err != nil {
		exitWithError("fatal: Not a git repository")
	}

	// Pick the same repository that gh itself would use
	repo, err := currentRepo()
	if err != nil {
		exitWithError("%s", redact(err.Error()))
	}

	var url string
	if listFlag {
		// Generate pull requests list URL
		url = repoURL(repo) + "/pulls"
	} else {
		currentBranch, onBranch := getCurrentBranch()

		if forceNewFlag {
			if !onBranch {
				exitWithError("--force-new needs a branch, but HEAD is detached")
			}
			// Force new PR page
			url = newPRURL(repo, currentBranch)
		} else {
			// Without an open PR, open the repository top page
			url = repoURL(repo)
			if onBranch {
				pr, err := findOpenPR()
				if err != nil {
					warn("failed to look up the pull request: %s", err.Error())
				} else if pr != nil {
					url = pr.URL
					verboseLog("Found existing PR", []string{fmt.Sprintf("#%d", pr.Number)})
				}
			}
		}
	}

	// Display URL
	fmt.Printf("%s%s%s\n", lightGreen, url, resetColor)

	// Open browser if available
	if err := openBrowser(url); err != nil {
		warn("failed to open the browser: %s", err.Error())
	}
}

func checkGitRepo() error {
	cmd := exec.Command("git", "rev-parse", "--git-dir")
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}

// currentRepo returns the repository that pull requests are opened against. Like
// gh, it honors GH_REPO and `gh repo set-default`, then prefers the remotes
// upstream, github and origin. Remotes on hosts gh is not logged in to are
// ignored.
func currentRepo() (repository.Repository, error) {
	if os.Getenv("GH_REPO") == "" && len(auth.KnownHosts()) == 0 {
		return repository.Repository{}, errors.New("gh is not logged in to any GitHub host, run `gh auth login`")
	}
	return repository.Current()
}

func repoURL(repo repository.Repository) string {
	return fmt.Sprintf("https://%s/%s/%s", repo.Host, url.PathEscape(repo.Owner), url.PathEscape(repo.Name))
}

// getCurrentBranch reports false on a detached HEAD.
func getCurrentBranch() (string, bool) {
	output, err := exec.Command("git", "symbolic-ref", "--quiet", "--short", "HEAD").Output()
	return strings.TrimSpace(string(output)), err == nil
}

// newPRURL returns the page for creating a pull request from the branch. It is
// the page of the repository the branch is pushed to: for a fork, GitHub compares
// the branch with the parent repository.
func newPRURL(base repository.Repository, branch string) string {
	head, headBranch := pushTarget(base, branch)
	return repoURL(head) + "/pull/new/" + escapePath(headBranch)
}

// pushTarget returns the repository and the branch name that `git push` uses for
// the local branch. It falls back to the base repository.
func pushTarget(base repository.Repository, branch string) (repository.Repository, string) {
	remote, headBranch := "", branch
	// A branch name cannot hold the characters that are special in a ref pattern
	if out, err := exec.Command("git", "for-each-ref",
		"--format=%(push:remotename)%00%(upstream:remotename)%00%(upstream:remoteref)", "refs/heads/"+branch).Output(); err == nil {
		if f := strings.Split(strings.TrimSpace(string(out)), "\x00"); len(f) == 3 {
			remote = f[0]
			// git pushes to a differently named branch only in this mode
			if name, ok := strings.CutPrefix(f[2], "refs/heads/"); ok && f[0] == f[1] && pushesToUpstream() {
				headBranch = name
			}
		}
	}
	if remote == "" {
		// git's default when nothing is configured
		remote = "origin"
	}

	out, err := exec.Command("git", "remote", "get-url", "--push", "--", remote).Output()
	if err != nil {
		return base, headBranch
	}
	head, err := parseRemoteURL(strings.TrimSpace(string(out)))
	if err != nil || !strings.EqualFold(head.Host, base.Host) {
		return base, headBranch
	}
	return head, headBranch
}

// parseRemoteURL returns the repository of a remote URL, resolving SSH aliases.
func parseRemoteURL(remoteURL string) (repository.Repository, error) {
	repo, err := repository.Parse(remoteURL)
	if err != nil {
		return repo, err
	}
	if !strings.HasPrefix(remoteURL, "http") {
		repo.Host = ssh.NewTranslator().Translate(&url.URL{Scheme: "ssh", Host: repo.Host}).Hostname()
	}
	return repo, nil
}

func pushesToUpstream() bool {
	out, err := exec.Command("git", "config", "push.default").Output()
	mode := strings.TrimSpace(string(out))
	return err == nil && (mode == "upstream" || mode == "tracking")
}

var userinfoRegex = regexp.MustCompile(`://.*@`)

// redact makes text from git or gh safe to print: it hides credentials in URLs and
// replaces characters that could control the terminal.
func redact(text string) string {
	printable := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, text)
	return userinfoRegex.ReplaceAllString(printable, "://***@")
}

// escapePath escapes each segment of a slash-separated URL path.
func escapePath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

// browserStartTime is how long to wait for the browser to report a failure.
const browserStartTime = time.Second

// openBrowser opens the URL in the browser that gh would use: GH_BROWSER, the
// browser setting of gh, BROWSER, or the default of the platform.
func openBrowser(url string) error {
	verboseLog("Opening in browser", []string{url})
	// The browser can outlive this process, so it must not hold our output open
	browser.Stdout, browser.Stderr = nil, nil
	b := ghbrowser.New("", nil, nil)

	// Some launchers run until the browser is closed, so only wait for failures
	// that show up early
	result := make(chan error, 1)
	go func() { result <- b.Browse(url) }()
	select {
	case err := <-result:
		return err
	case <-time.After(browserStartTime):
		return nil
	}
}

func verboseLog(cmd string, args []string) {
	if verbose {
		msg := fmt.Sprintf("$ %s %s", cmd, strings.Join(args, " "))
		if isatty.IsTerminal(os.Stderr.Fd()) && magenta != "" {
			msg = fmt.Sprintf("%s%s%s", magenta, msg, resetColor)
		}
		fmt.Fprintln(os.Stderr, msg)
	}
}

func colorizeOutput() bool {
	switch colorFlag {
	case "always":
		return true
	case "never":
		return false
	default:
		return isatty.IsTerminal(os.Stdout.Fd())
	}
}

// findOpenPR returns the open pull request of the current branch, or nil. gh knows
// about forks, push settings and GitHub Enterprise, and keeps each token to its
// own host.
func findOpenPR() (*PullRequest, error) {
	args := []string{"pr", "view", "--json", "number,url,state"}
	verboseLog("gh", args)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stdout, stderr, err := gh.ExecContext(ctx, args...)
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.HasPrefix(msg, "no pull requests found") {
			return nil, nil
		}
		if ctx.Err() != nil {
			return nil, errors.New("gh timed out")
		}
		if msg == "" {
			return nil, err
		}
		return nil, errors.New(msg)
	}

	var pr PullRequest
	if err := json.Unmarshal(stdout.Bytes(), &pr); err != nil {
		return nil, err
	}
	// gh falls back to merged and closed pull requests
	if pr.State != "OPEN" {
		return nil, nil
	}
	return &pr, nil
}

func warn(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "Warning: %s\n", redact(fmt.Sprintf(format, args...)))
}

func exitWithError(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "%s%s%s\n", lightRed, fmt.Sprintf(format, args...), resetColor)
	osExit(1)
}
