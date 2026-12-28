package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/repository"
)

// testEnv is an isolated working directory whose PATH only holds a git wrapper
// plus the fake commands a test installs, so no test reaches the real gh,
// browser or network.
type testEnv struct {
	t      *testing.T
	binDir string
	opened string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake commands are shell scripts")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	e := &testEnv{t: t, binDir: t.TempDir()}
	e.opened = filepath.Join(e.binDir, "opened.txt")
	e.command("git", fmt.Sprintf("PATH='%s' exec '%s' \"$@\"", os.Getenv("PATH"), git))

	t.Setenv("PATH", e.binDir)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Chdir(t.TempDir())
	// go-gh reads the configuration once per process, so tests choose the known
	// hosts through the environment.
	for _, name := range []string{"GH_BROWSER", "BROWSER", "GH_HOST", "GH_REPO", "GH_PATH", "GITHUB_TOKEN"} {
		t.Setenv(name, "")
	}
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "test-token")
	return e
}

// newRepoEnv is newTestEnv inside a repository on the given branch, with a
// logged-in gh and a working browser.
func newRepoEnv(t *testing.T, branch string, remotes ...string) *testEnv {
	t.Helper()
	e := newTestEnv(t)
	e.git("init", "-q", "-b", branch)
	for i := 0; i < len(remotes); i += 2 {
		e.git("remote", "add", remotes[i], remotes[i+1])
	}
	e.fakeGH("echo unexpected gh call: $* >&2; exit 1")
	e.fakeBrowser("exit 0")
	return e
}

func (e *testEnv) command(name, script string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.binDir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		e.t.Fatal(err)
	}
}

// fakeGH installs a gh that runs the script for the pull request lookup.
func (e *testEnv) fakeGH(script string) {
	e.command("gh", `if [ "$*" != "pr view --json number,url,state" ]; then echo "unexpected arguments: $*" >&2; exit 1; fi
`+script)
}

func (e *testEnv) fakeBrowser(script string) {
	e.command("open", script)
	e.command("xdg-open", script)
}

// recordBrowser makes the browser record its arguments for wantOpened. Only
// tests that call wantOpened may use it: the browser outlives main, and a late
// write would race with the removal of the temporary directory.
func (e *testEnv) recordBrowser() {
	e.fakeBrowser(fmt.Sprintf(`echo "$*" > '%[1]s.tmp' && /bin/mv '%[1]s.tmp' '%[1]s'`, e.opened))
}

func (e *testEnv) git(args ...string) {
	e.t.Helper()
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (e *testEnv) detachHead() {
	e.t.Helper()
	e.git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
	e.git("checkout", "-q", "--detach")
}

// wantOpened waits for the browser, which is started without being waited for.
func (e *testEnv) wantOpened(url string) {
	e.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if b, err := os.ReadFile(e.opened); err == nil {
			if got := strings.TrimSpace(string(b)); got != url {
				e.t.Errorf("browser opened %q, want %q", got, url)
			}
			return
		}
	}
	e.t.Errorf("browser was not opened, want %q", url)
}

// setGlobal sets a package variable for the duration of the test.
func setGlobal[T any](t *testing.T, p *T, v T) {
	t.Helper()
	orig := *p
	*p = v
	t.Cleanup(func() { *p = orig })
}

// capture returns what f writes to the given standard stream.
func capture(t *testing.T, stream **os.File, f func()) string {
	t.Helper()
	tmp, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer tmp.Close()
	orig := *stream
	*stream = tmp
	defer func() { *stream = orig }()
	f()
	b, err := os.ReadFile(tmp.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type result struct {
	stdout, stderr string
	exitCode       int
}

// runMain runs main() in-process with the given arguments.
func runMain(t *testing.T, args ...string) result {
	t.Helper()
	for _, p := range []*string{&green, &lightGreen, &red, &lightRed, &magenta, &resetColor} {
		setGlobal(t, p, *p)
	}
	setGlobal(t, &verbose, false)
	setGlobal(t, &colorFlag, "")
	setGlobal(t, &listFlag, false)
	setGlobal(t, &forceNewFlag, false)
	setGlobal(t, &flag.Usage, flag.Usage)
	setGlobal(t, &flag.CommandLine, flag.NewFlagSet("gh-open", flag.PanicOnError))
	setGlobal(t, &os.Args, append([]string{"gh-open"}, args...))

	type exit struct{ code int }
	setGlobal(t, &osExit, func(code int) { panic(exit{code}) })

	var r result
	r.stdout = capture(t, &os.Stdout, func() {
		r.stderr = capture(t, &os.Stderr, func() {
			defer func() {
				if p := recover(); p != nil {
					e, ok := p.(exit)
					if !ok {
						panic(p)
					}
					r.exitCode = e.code
				}
			}()
			main()
		})
	})
	return r
}

const originURL = "https://github.com/him0/gh-open.git"

const (
	ghOpenPR   = `echo '{"number":12,"state":"OPEN","url":"https://github.com/him0/gh-open/pull/12"}'`
	ghMergedPR = `echo '{"number":12,"state":"MERGED","url":"https://github.com/him0/gh-open/pull/12"}'`
	ghNoPR     = `echo 'no pull requests found for branch "feature/x"' >&2; exit 1`
)

func TestMainOpensURL(t *testing.T) {
	const top = "https://github.com/him0/gh-open"
	tests := []struct {
		name   string
		args   []string
		gh     string // "": gh must not be called
		want   string
		stderr string
	}{
		{"open PR", nil, ghOpenPR, top + "/pull/12", ""},
		{"no PR opens repository top", nil, ghNoPR, top, ""},
		{"merged PR opens repository top", nil, ghMergedPR, top, ""},
		{"gh failure", nil, "printf 'bad\\033[1m https://u:secret@h/' >&2; exit 1", top, "Warning: failed to look up the pull request: bad?[1m https://***@h/\n"},
		{"silent gh failure", nil, "exit 4", top, "Warning: failed to look up the pull request: gh execution failed: exit status 4\n"},
		{"invalid output", nil, "echo '{'", top, "Warning: failed to look up the pull request: unexpected end of JSON input\n"},
		{"--force-new skips the PR lookup", []string{"--force-new"}, "", top + "/pull/new/feature/x", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRepoEnv(t, "feature/x", "origin", originURL)
			e.recordBrowser()
			if tt.gh != "" {
				e.fakeGH(tt.gh)
			}
			got := runMain(t, tt.args...)
			if want := (result{stdout: tt.want + "\n", stderr: tt.stderr}); got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
			e.wantOpened(tt.want)
		})
	}
}

func TestNewPRURL(t *testing.T) {
	const fork, parent = "https://github.com/me/fork", "git@github.com:up/repo.git"
	tests := []struct {
		name    string
		remotes []string
		config  []string
		want    string
	}{
		{"single remote", []string{"origin", parent}, nil, "up/repo/pull/new/feature/x"},
		{"unknown remote name", []string{"other", parent}, nil, "up/repo/pull/new/feature/x"},
		{"fork as origin", []string{"origin", fork, "upstream", parent}, nil, "me/fork/pull/new/feature/x"},
		{"tracks the fork", []string{"mine", fork, "upstream", parent},
			[]string{"branch.feature/x.remote", "mine", "branch.feature/x.merge", "refs/heads/feature/x"}, "me/fork/pull/new/feature/x"},
		{"started from upstream main", []string{"origin", fork, "upstream", parent},
			[]string{"branch.feature/x.remote", "upstream", "branch.feature/x.merge", "refs/heads/main", "branch.feature/x.pushRemote", "origin", "push.default", "upstream"},
			"me/fork/pull/new/feature/x"},
		{"other name without push.default=upstream", []string{"origin", parent},
			[]string{"branch.feature/x.remote", "origin", "branch.feature/x.merge", "refs/heads/main"}, "up/repo/pull/new/feature/x"},
		{"other name with push.default=upstream", []string{"origin", parent},
			[]string{"branch.feature/x.remote", "origin", "branch.feature/x.merge", "refs/heads/y#1", "push.default", "upstream"}, "up/repo/pull/new/y%231"},
		{"push URL", []string{"origin", parent}, []string{"remote.origin.pushurl", fork}, "me/fork/pull/new/feature/x"},
		{"push to another host", []string{"origin", parent}, []string{"remote.origin.pushurl", "https://gitlab.com/me/fork"}, "up/repo/pull/new/feature/x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRepoEnv(t, "feature/x", tt.remotes...)
			// A born branch, so that git reports its push settings
			e.git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
			for i := 0; i < len(tt.config); i += 2 {
				e.git("config", tt.config[i], tt.config[i+1])
			}
			if got, want := runMain(t, "--force-new"), (result{stdout: "https://github.com/" + tt.want + "\n"}); got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestMainEscapesBranch(t *testing.T) {
	newRepoEnv(t, "fix/a&state=all#1%41", "origin", originURL)
	const want = "https://github.com/him0/gh-open/pull/new/fix/a&state=all%231%2541"
	if got := runMain(t, "--force-new"); got != (result{stdout: want + "\n"}) {
		t.Errorf("got %+v, want stdout %q", got, want)
	}
}

// The PR list needs no branch, so it also works on a detached HEAD.
func TestMainList(t *testing.T) {
	e := newRepoEnv(t, "main", "origin", originURL)
	e.detachHead()
	e.recordBrowser()
	const want = "https://github.com/him0/gh-open/pulls"
	if got := runMain(t, "--list"); got != (result{stdout: want + "\n"}) {
		t.Errorf("got %+v, want stdout %q", got, want)
	}
	e.wantOpened(want)
}

func TestMainDetachedHead(t *testing.T) {
	newRepoEnv(t, "main", "origin", originURL).detachHead() // gh must not be called
	if got, want := runMain(t), (result{stdout: "https://github.com/him0/gh-open\n"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestMainInvalidColor(t *testing.T) {
	newRepoEnv(t, "main", "origin", originURL)
	want := result{stderr: "invalid value \"--list\" for --color: use always, never or auto\n", exitCode: 2}
	if got := runMain(t, "--color", "--list"); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestMainBrowser(t *testing.T) {
	const url = "https://github.com/him0/gh-open/pulls"
	t.Run("failure is reported", func(t *testing.T) {
		newRepoEnv(t, "main", "origin", originURL).fakeBrowser("echo noise; exit 3")
		want := result{stdout: url + "\n", stderr: "Warning: failed to open the browser: exit status 3\n"}
		if got := runMain(t, "--list"); got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("GH_BROWSER", func(t *testing.T) {
		e := newRepoEnv(t, "main", "origin", originURL)
		e.command("my-browser", fmt.Sprintf(`echo "$*" > '%s'`, e.opened))
		t.Setenv("GH_BROWSER", "my-browser --tab")
		runMain(t, "--list")
		e.wantOpened("--tab " + url)
	})
}

func TestMainErrors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T)
		want  string
	}{
		{"not a repository", func(t *testing.T) { newTestEnv(t) }, "fatal: Not a git repository"},
		{"no remotes", func(t *testing.T) { newRepoEnv(t, "main") },
			"unable to determine current repository, no git remotes configured for this repository"},
		{"not a known host, credentials are not shown", func(t *testing.T) { newRepoEnv(t, "main", "origin", "https://user:secret@gitlab.com/o/r.git") },
			"unable to determine current repository, none of the git remotes configured for this repository point to a known GitHub host"},
		{"not logged in", func(t *testing.T) {
			newRepoEnv(t, "main", "origin", originURL)
			t.Setenv("GH_TOKEN", "")
		}, "gh is not logged in to any GitHub host, run `gh auth login`"},
		{"--force-new on a detached HEAD", func(t *testing.T) { newRepoEnv(t, "main", "origin", originURL).detachHead() },
			"--force-new needs a branch, but HEAD is detached"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)
			if got, want := runMain(t, "--force-new"), (result{stderr: tt.want + "\n", exitCode: 1}); got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestMainColor(t *testing.T) {
	t.Run("URL", func(t *testing.T) {
		newRepoEnv(t, "main", "origin", originURL)
		want := "\033[32;1mhttps://github.com/him0/gh-open/pulls\033[0m\n"
		if got := runMain(t, "--list", "--color=always"); got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
	})
	t.Run("error", func(t *testing.T) {
		newTestEnv(t)
		want := "\033[31;1mfatal: Not a git repository\033[0m\n"
		if got := runMain(t, "--color=always"); got.stderr != want {
			t.Errorf("stderr = %q, want %q", got.stderr, want)
		}
	})
}

func TestMainVerbose(t *testing.T) {
	t.Run("existing PR and browser command", func(t *testing.T) {
		e := newRepoEnv(t, "main", "origin", originURL)
		e.fakeGH(ghOpenPR)
		// Even with --color=always, the log is plain when stderr is not a terminal.
		got := runMain(t, "--verbose", "--color=always").stderr
		want := "$ gh pr view --json number,url,state\n$ Found existing PR #12\n$ Opening in browser https://github.com/him0/gh-open/pull/12\n"
		if got != want {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	})
	t.Run("PR lookup and browser failures are reported without failing", func(t *testing.T) {
		e := newTestEnv(t)
		e.git("init", "-q", "-b", "main")
		e.git("remote", "add", "origin", originURL)
		got := runMain(t, "--verbose")
		for _, want := range []string{"Warning: failed to look up the pull request: ", "Warning: failed to open the browser: "} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("stderr = %q, want it to contain %q", got.stderr, want)
			}
		}
		if got.exitCode != 0 {
			t.Errorf("exit code = %d, want 0", got.exitCode)
		}
	})
}

func TestOpenBrowserDoesNotWait(t *testing.T) {
	e := newTestEnv(t)
	e.fakeBrowser("exec /bin/sleep 3")
	start := time.Now()
	if err := openBrowser("https://example.com"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("openBrowser took %v, want it to return while the browser runs", d)
	}
}

func TestMainUsage(t *testing.T) {
	newRepoEnv(t, "main", "origin", originURL)
	runMain(t, "--list")
	// main has installed its own usage function; runMain restores it on cleanup.
	got := capture(t, &os.Stderr, func() { flag.Usage() })
	want := `Usage: gh-open [options]

Options:
  --verbose
        verbose output
  --color string
        colorize output (always, never, auto) (default "auto")
  --list
        open the pull requests list
  --force-new
        force open new PR page even if existing PR exists
`
	if got != want {
		t.Errorf("usage = %q, want %q", got, want)
	}
}

func TestCurrentRepo(t *testing.T) {
	tests := []struct {
		name    string
		remotes []string
		want    string
	}{
		{"upstream first", []string{"origin", "github", "upstream", "other"}, "upstream"},
		{"github before origin", []string{"origin", "github", "other"}, "github"},
		{"origin before others", []string{"other", "origin", "another"}, "origin"},
		{"first by name without a known remote", []string{"d", "b", "e", "c", "a"}, "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRepoEnv(t, "main")
			for _, r := range tt.remotes {
				e.git("remote", "add", r, "https://github.com/"+r+"/repo")
			}
			got, err := currentRepo()
			if want := (repository.Repository{Host: "github.com", Owner: tt.want, Name: "repo"}); err != nil || got != want {
				t.Errorf("got %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestMainRemoteURLs(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:owner/repo.git":             "https://github.com/owner/repo",
		"git@GitHub.com:owner/repo":                 "https://github.com/owner/repo",
		"ssh://git@github.com/owner/repo.git":       "https://github.com/owner/repo",
		"https://github.com/owner/repo.git":         "https://github.com/owner/repo",
		"https://github.com/owner/repo/":            "https://github.com/owner/repo",
		"https://user:secret@github.com/owner/repo": "https://github.com/owner/repo",
		"https://github.com/owner/re%3Fpo%23":       "https://github.com/owner/re%3Fpo%23",
		"git@work:owner/repo.git":                   "https://github.com/owner/repo",
		"git@ghe.example.com:owner/repo.git":        "https://ghe.example.com/owner/repo",
	} {
		t.Run(in, func(t *testing.T) {
			e := newRepoEnv(t, "main", "origin", in)
			t.Setenv("GH_HOST", "ghe.example.com")
			// Resolve the SSH alias "work"
			e.command("ssh", `for h; do :; done; [ "$h" = work ] && h=github.com; echo "hostname $h"`)
			for flag, path := range map[string]string{"--list": "/pulls", "--force-new": "/pull/new/main"} {
				if got := runMain(t, flag); got != (result{stdout: want + path + "\n"}) {
					t.Errorf("%s: got %+v, want %q", flag, got, want+path)
				}
			}
		})
	}
}

func TestColorizeOutput(t *testing.T) {
	// Standard output is a regular file here. Terminals, and "never", which only
	// matters on them, are in tty_linux_test.go.
	for flagValue, want := range map[string]bool{"always": true, "auto": false, "unknown": false} {
		t.Run(flagValue, func(t *testing.T) {
			setGlobal(t, &colorFlag, flagValue)
			capture(t, &os.Stdout, func() {
				if got := colorizeOutput(); got != want {
					t.Errorf("got %v, want %v", got, want)
				}
			})
		})
	}
}
