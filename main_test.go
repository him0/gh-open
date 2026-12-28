package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const testToken = "test-token"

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
	stubHTTP(t, func(req *http.Request) (*http.Response, error) {
		t.Errorf("unexpected HTTP request: %s", req.URL)
		return nil, errors.New("unexpected request")
	})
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
	e.fakeGH()
	e.fakeBrowser("exit 0")
	return e
}

func (e *testEnv) command(name, script string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.binDir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) fakeGH() {
	e.command("gh", `[ "$*" = "auth token --hostname github.com" ] && echo `+testToken)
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func stubHTTP(t *testing.T, f roundTripFunc) {
	t.Helper()
	orig := http.DefaultTransport
	http.DefaultTransport = f
	t.Cleanup(func() { http.DefaultTransport = orig })
}

func respond(status int, body string) roundTripFunc {
	return func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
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

func TestMainOpensURL(t *testing.T) {
	const existing = `[{"number":12,"html_url":"https://github.com/him0/gh-open/pull/12"}]`
	tests := []struct {
		name string
		args []string
		api  roundTripFunc // nil: the API must not be called
		want string
	}{
		{"existing PR", nil, respond(200, existing), "https://github.com/him0/gh-open/pull/12"},
		{"no PR opens repository top", nil, respond(200, `[]`), "https://github.com/him0/gh-open"},
		{"API failure falls back to new PR", nil, respond(500, ``), "https://github.com/him0/gh-open/pull/new/feature/x"},
		{"--force-new skips the PR lookup", []string{"--force-new"}, nil, "https://github.com/him0/gh-open/pull/new/feature/x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRepoEnv(t, "feature/x", "origin", originURL)
			e.recordBrowser()
			if tt.api != nil {
				stubHTTP(t, tt.api)
			}
			got := runMain(t, tt.args...)
			if want := (result{stdout: tt.want + "\n"}); got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
			e.wantOpened(tt.want)
		})
	}
}

func TestMainEscapesBranch(t *testing.T) {
	const branch, want = "fix/a&state=all#1%41", "https://github.com/him0/gh-open/pull/new/fix/a&state=all%231%2541"
	for _, args := range [][]string{{"--force-new"}, nil} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			newRepoEnv(t, branch, "origin", originURL)
			stubHTTP(t, func(r *http.Request) (*http.Response, error) {
				q := r.URL.Query()
				if len(q) != 2 || q.Get("head") != "him0:"+branch || q.Get("state") != "open" {
					t.Errorf("query = %v, want the branch in head only", q)
				}
				return respond(500, ``)(r)
			})
			if got := runMain(t, args...); got != (result{stdout: want + "\n"}) {
				t.Errorf("got %+v, want stdout %q", got, want)
			}
		})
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

func TestMainErrors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T)
		want  string
	}{
		{"not a repository", func(t *testing.T) { newTestEnv(t) }, "fatal: Not a git repository"},
		{"no remotes", func(t *testing.T) { newRepoEnv(t, "main") }, "no git remotes found"},
		{"not GitHub", func(t *testing.T) { newRepoEnv(t, "main", "origin", "https://gitlab.com/o/r.git") },
			"Failed to extract GitHub repository URL: not a GitHub repository URL: https://gitlab.com/o/r.git"},
		{"credentials and control characters", func(t *testing.T) {
			newRepoEnv(t, "main", "origin", "https://user:secret@github.com/o/r\x1b]0;x\a.git")
		}, "Failed to extract GitHub repository URL: not a GitHub repository URL: https://***@github.com/o/r?]0;x?.git"},
		{"detached HEAD", func(t *testing.T) { newRepoEnv(t, "main", "origin", originURL).detachHead() },
			"Failed to get current branch: exit status 128"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)
			if got, want := runMain(t), (result{stderr: tt.want + "\n", exitCode: 1}); got != want {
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
		stubHTTP(t, respond(200, `[{"number":12,"html_url":"https://example.com/12"}]`))
		browser := "xdg-open"
		if runtime.GOOS == "darwin" {
			browser = "open"
		}
		// Even with --color=always, the log is plain when stderr is not a terminal.
		got := runMain(t, "--verbose", "--color=always").stderr
		want := "$ Found existing PR #12\n$ " + filepath.Join(e.binDir, browser) + " https://example.com/12\n"
		if got != want {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	})
	t.Run("PR lookup and browser failures are reported without failing", func(t *testing.T) {
		e := newTestEnv(t)
		e.git("init", "-q", "-b", "main")
		e.git("remote", "add", "origin", originURL)
		got := runMain(t, "--verbose")
		for _, want := range []string{"$ Warning: Failed to check existing PR ", "$ Failed to open browser "} {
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
        open pull requests list instead of new PR
  --force-new
        force open new PR page even if existing PR exists
`
	if got != want {
		t.Errorf("usage = %q, want %q", got, want)
	}
}

func TestGetMainRemote(t *testing.T) {
	tests := []struct {
		name    string
		remotes []string
		want    string
	}{
		{"upstream first", []string{"origin", "github", "upstream", "other"}, "upstream"},
		{"github before origin", []string{"origin", "github", "other"}, "github"},
		{"origin before others", []string{"other", "origin", "another"}, "origin"},
		{"first by name without a known remote", []string{"d", "b", "e", "c", "a"}, "a"},
		{"only an unknown remote", []string{"other"}, "other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRepoEnv(t, "main")
			for _, r := range tt.remotes {
				e.git("remote", "add", r, "https://github.com/"+r+"/repo")
			}
			got, err := getMainRemote()
			if err != nil {
				t.Fatal(err)
			}
			if want := (Remote{tt.want, "https://github.com/" + tt.want + "/repo"}); *got != want {
				t.Errorf("got %+v, want %+v", *got, want)
			}
		})
	}

	t.Run("git failure", func(t *testing.T) {
		newTestEnv(t)
		var exitErr *exec.ExitError
		if got, err := getMainRemote(); got != nil || !errors.As(err, &exitErr) {
			t.Errorf("got %v, %v; want the git error", got, err)
		}
	})
}

func TestGetRemotesUsesFetchURL(t *testing.T) {
	e := newRepoEnv(t, "main", "origin", originURL)
	e.git("remote", "set-url", "--push", "origin", "https://github.com/fork/push.git")
	got, err := getRemotes()
	if want := []Remote{{"origin", originURL}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
}

func TestExtractGitHubURL(t *testing.T) {
	tests := []struct{ in, want string }{ // want "": error
		{"git@github.com:owner/repo.git", "owner/repo"},
		{"git@github.com:owner/repo", "owner/repo"},
		{"https://github.com/owner/repo.git", "owner/repo"},
		{"https://github.com/owner/repo", "owner/repo"},
		{"https://github.com/owner/re?po#\x1b", "owner/re%3Fpo%23%1B"},
		{"git@github.com:owner/re?po", "owner/re%3Fpo"},
		{"https://github.com/owner", ""},
		{"git@github.com:owner", ""},
		{"https://githubXcom/owner/repo", ""},
		{"git@githubXcom:owner/repo", ""},
		{"https://example.com/https://github.com/owner/repo", ""},
		{"x-git@github.com:owner/repo", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := extractGitHubURL(tt.in)
			if got != tt.want || (err != nil) != (tt.want == "") {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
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

func TestCheckExistingPRRequest(t *testing.T) {
	newRepoEnv(t, "main")
	var req *http.Request
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		req = r
		return respond(200, `[{"number":1,"html_url":"u1","head":{"ref":"feature/x"}},{"number":2}]`)(r)
	})
	pr, err := checkExistingPR("owner/repo", "feature/x")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 1 || pr.URL != "u1" || pr.Head.Ref != "feature/x" {
		t.Errorf("got %+v, want the first PR", *pr)
	}

	if got, want := req.Method+" "+req.URL.String(), "GET https://api.github.com/repos/owner/repo/pulls?head=owner:feature%2Fx&state=open"; got != want {
		t.Errorf("request = %q, want %q", got, want)
	}
	if got, want := req.Header.Get("Authorization"), "token "+testToken; got != want {
		t.Errorf("Authorization = %q, want %q", got, want)
	}
	if got, want := req.Header.Get("Accept"), "application/vnd.github.v3+json"; got != want {
		t.Errorf("Accept = %q, want %q", got, want)
	}
	deadline, ok := req.Context().Deadline()
	if left := time.Until(deadline); !ok || left > 10*time.Second || left < 9500*time.Millisecond {
		t.Errorf("request deadline in %v (set: %v), want about 10s", left, ok)
	}
}

type trackedBody struct {
	io.Reader
	closed bool
}

func (b *trackedBody) Close() error { b.closed = true; return nil }

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestCheckExistingPRErrors(t *testing.T) {
	errNetwork := errors.New("network down")
	errRead := errors.New("connection reset")
	body := &trackedBody{Reader: failingReader{errRead}}
	tests := []struct {
		name, repo, branch string
		api                roundTripFunc // nil: the API must not be called
		want               string
	}{
		{"repository without owner", "repo", "b", nil, "invalid repository URL format"},
		{"repository with extra path", "o/r/x", "b", nil, "invalid repository URL format"},
		{"invalid request URL", "o/r\x7f", "b", nil, "invalid control character in URL"},
		{"network error", "o/r", "b", func(*http.Request) (*http.Response, error) { return nil, errNetwork }, errNetwork.Error()},
		{"non-200 status", "o/r", "b", respond(404, `[]`), "GitHub API returned status 404"},
		{"body read error", "o/r", "b", func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: body, Request: r}, nil
		}, errRead.Error()},
		{"invalid JSON", "o/r", "b", respond(200, `{`), "unexpected end of JSON input"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newRepoEnv(t, "main")
			if tt.api != nil {
				stubHTTP(t, tt.api)
			}
			pr, err := checkExistingPR(tt.repo, tt.branch)
			if pr != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, %v; want error containing %q", pr, err, tt.want)
			}
		})
	}
	if !body.closed {
		t.Error("response body was not closed")
	}
}
