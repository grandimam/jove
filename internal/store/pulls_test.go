package store

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"jove.run/jove/internal/api"
)

const baseSHA = "0123456789abcdef0123456789abcdef01234567"

// withRepo connects weekend-hackers/recipe-app to weekend-org/recipe-app
// (GitHub repository 1001, installation 200).
func withRepo(t *testing.T, s *Store, u User) {
	t.Helper()
	ctx := context.Background()
	if err := s.UpsertInstallation(ctx, Installation{ID: 200, Account: "weekend-org", AccountID: 2000, AccountType: "Organization", RepositorySelection: "all"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProjectRepo(ctx, u, "weekend-hackers", "recipe-app",
		ProjectRepo{ID: 1001, FullName: "weekend-org/recipe-app", HTMLURL: "https://github.com/weekend-org/recipe-app", InstallationID: 200}); err != nil {
		t.Fatal(err)
	}
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func someChanges() *api.Changes {
	return &api.Changes{
		BaseSHA: baseSHA,
		Diff:    "diff --git a/README.md b/README.md\n",
		Files: []api.FileChange{
			{Path: "README.md", Mode: "100644", Content: b64("# hi\n")},
			{Path: "old.txt", Deleted: true},
		},
	}
}

func TestClaimCarriesTheRepo(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	r, _ := register(t, s, aisha, "macbook")
	addTask(t, s, aisha, "no repo yet", "")
	c, _, err := s.ClaimTask(ctx, r, lease)
	if err != nil || c.Repo != nil {
		t.Fatalf("claim without a repo = %+v, %v", c.Repo, err)
	}

	withRepo(t, s, aisha)
	addTask(t, s, aisha, "with a repo", "")
	c, _, err = s.ClaimTask(ctx, r, lease)
	if err != nil || c.Repo == nil || *c.Repo != (ProjectRepo{ID: 1001, FullName: "weekend-org/recipe-app", InstallationID: 200}) {
		t.Fatalf("claim with a repo = %+v, %v", c.Repo, err)
	}

	// Uninstalling the App keeps the repo but loses the installation.
	if err := s.DeleteInstallation(ctx, 200); err != nil {
		t.Fatal(err)
	}
	addTask(t, s, aisha, "uninstalled", "")
	c, _, _ = s.ClaimTask(ctx, r, lease)
	if c.Repo == nil || c.Repo.InstallationID != 0 {
		t.Fatalf("claim after uninstall = %+v", c.Repo)
	}
}

func TestReturnAndFailClaim(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	withRepo(t, s, aisha)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "mint fails", "")

	c, _ := claim(t, s, r)
	if err := s.ReturnClaim(ctx, c.AttemptID); err != nil {
		t.Fatal(err)
	}
	d := taskDetail(t, s, aisha, task.Number)
	if d.Status != api.StatusQueued || d.Attempts != 0 || d.Runner != "" || len(d.History) != 1 {
		t.Fatalf("after returning the claim: %+v", d)
	}
	var expiries int
	s.db.QueryRow(`SELECT lease_expiries FROM tasks WHERE number = ?`, task.Number).Scan(&expiries)
	if expiries != 0 {
		t.Fatalf("returning a claim counted %d expiries", expiries)
	}
	// The next claim is attempt 1 again, and returning it twice is harmless.
	c, _ = claim(t, s, r)
	if c.Attempt != 1 {
		t.Fatalf("claim after return = attempt %d", c.Attempt)
	}

	if err := s.FailClaim(ctx, c.AttemptID, "jove lost access"); err != nil {
		t.Fatal(err)
	}
	if err := s.ReturnClaim(ctx, c.AttemptID); err != nil {
		t.Fatal(err)
	}
	d = taskDetail(t, s, aisha, task.Number)
	if d.Status != api.StatusFailed || len(d.AttemptLog) != 1 || d.AttemptLog[0].Error != "jove lost access" {
		t.Fatalf("after failing the claim: %+v", d)
	}
}

func TestCompleteWithChanges(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	r, _ := register(t, s, aisha, "macbook")

	// Without a repository there's nowhere to open a pull request.
	addTask(t, s, aisha, "no repo", "")
	c, _ := claim(t, s, r)
	_, err := s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Changes: someChanges()})
	wantKind(t, err, ErrInvalid)
	if _, err := s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Summary: "legacy"}); err != nil {
		t.Fatal(err)
	}

	withRepo(t, s, aisha)
	task := addTask(t, s, aisha, "Add search", "")
	c, _ = claim(t, s, r)
	_, err = s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{PRURL: "https://x/1", Changes: someChanges()})
	wantKind(t, err, ErrInvalid)
	done, err := s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Summary: "added search", Changes: someChanges()})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != api.StatusReview || done.PR == nil || *done.PR != (api.PullRequest{State: api.PROpening}) {
		t.Fatalf("completed = %+v, PR %+v", done, done.PR)
	}
	d := taskDetail(t, s, aisha, task.Number)
	if d.AttemptLog[0].Diff != "diff --git a/README.md b/README.md\n" {
		t.Fatalf("attempt log = %+v", d.AttemptLog)
	}
	list, _ := s.ListTasks(ctx, aisha, "weekend-hackers", "recipe-app", api.StatusReview)
	if len(list) != 1 || list[0].PR == nil || list[0].PR.State != api.PROpening {
		t.Fatalf("listed = %+v", list)
	}

	ids, err := s.OpeningPRs(ctx)
	if err != nil || len(ids) != 1 || ids[0] != c.AttemptID {
		t.Fatalf("opening = %v, %v", ids, err)
	}
	p, err := s.Publication(ctx, c.AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Repo != "weekend-org/recipe-app" || p.RepoID != 1001 || p.InstallationID != 200 || p.BaseSHA != baseSHA || p.Title != "Add search" ||
		p.Summary != "added search" || p.RunnerOwner != "aisha" || p.RunnerName != "macbook" || p.Agent != "fake" ||
		p.Owner != "weekend-hackers" || p.Project != "recipe-app" || p.Task != task.Number || p.Attempt != 1 || !p.Current {
		t.Fatalf("publication = %+v", p)
	}
	if len(p.Files) != 2 || p.Files[0].Path != "README.md" || p.Files[0].Mode != "100644" || string(p.Files[0].Content) != "# hi\n" || p.Files[0].Deleted ||
		p.Files[1].Path != "old.txt" || !p.Files[1].Deleted || p.Files[1].Content != nil || p.Files[1].Mode != "" {
		t.Fatalf("files = %+v", p.Files)
	}

	if superseded, err := s.PROpened(ctx, c.AttemptID, 7, "https://github.com/weekend-org/recipe-app/pull/7", "jove/recipe-app-2"); err != nil || superseded {
		t.Fatalf("opened: superseded %v, %v", superseded, err)
	}
	d = taskDetail(t, s, aisha, task.Number)
	want := api.PullRequest{Number: 7, URL: "https://github.com/weekend-org/recipe-app/pull/7", Branch: "jove/recipe-app-2", State: api.PROpen}
	if d.PR == nil || *d.PR != want || d.AttemptLog[0].PRURL != want.URL {
		t.Fatalf("opened = %+v", d.PR)
	}
	if _, err := s.Publication(ctx, c.AttemptID); err == nil {
		t.Fatal("an open pull request is still waiting to be published")
	}
	var files int
	s.db.QueryRow(`SELECT COUNT(*) FROM attempt_files`).Scan(&files)
	if files != 0 {
		t.Fatalf("%d files kept after the pull request opened", files)
	}

	// An empty change set goes to review with no pull request.
	empty := addTask(t, s, aisha, "nothing to do", "")
	c, _ = claim(t, s, r)
	got, err := s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Changes: &api.Changes{BaseSHA: baseSHA}})
	if err != nil || got.Status != api.StatusReview || got.PR != nil || got.Number != empty.Number {
		t.Fatalf("empty changes = %+v, %v", got, err)
	}
}

func TestValidateChanges(t *testing.T) {
	file := func(path string) api.FileChange { return api.FileChange{Path: path, Mode: "100644", Content: b64("x")} }
	for name, c := range map[string]api.Changes{
		"short base":     {BaseSHA: "abc123"},
		"non-hex base":   {BaseSHA: strings.Repeat("g", 40)},
		"absolute path":  {BaseSHA: baseSHA, Files: []api.FileChange{file("/etc/passwd")}},
		"dot dot":        {BaseSHA: baseSHA, Files: []api.FileChange{file("../x")}},
		"inner dot dot":  {BaseSHA: baseSHA, Files: []api.FileChange{file("a/../../x")}},
		"unclean":        {BaseSHA: baseSHA, Files: []api.FileChange{file("a//b")}},
		"dot slash":      {BaseSHA: baseSHA, Files: []api.FileChange{file("./a")}},
		"git dir":        {BaseSHA: baseSHA, Files: []api.FileChange{file(".git/config")}},
		"nested git dir": {BaseSHA: baseSHA, Files: []api.FileChange{file("sub/.GIT/hooks/pre-commit")}},
		"backslash":      {BaseSHA: baseSHA, Files: []api.FileChange{file(`a\b`)}},
		"nul":            {BaseSHA: baseSHA, Files: []api.FileChange{file("a\x00b")}},
		"empty path":     {BaseSHA: baseSHA, Files: []api.FileChange{file("")}},
		"twice":          {BaseSHA: baseSHA, Files: []api.FileChange{file("a"), file("a")}},
		"submodule":      {BaseSHA: baseSHA, Files: []api.FileChange{{Path: "a", Mode: "160000", Content: b64("b")}}},
		"no mode":        {BaseSHA: baseSHA, Files: []api.FileChange{{Path: "a", Content: b64("b")}}},
		"deleted mode":   {BaseSHA: baseSHA, Files: []api.FileChange{{Path: "a", Mode: "100644", Deleted: true}}},
		"deleted body":   {BaseSHA: baseSHA, Files: []api.FileChange{{Path: "a", Content: b64("b"), Deleted: true}}},
		"bad base64":     {BaseSHA: baseSHA, Files: []api.FileChange{{Path: "a", Mode: "100644", Content: "!!"}}},
		"too many":       {BaseSHA: baseSHA, Files: make([]api.FileChange, api.MaxChangedFiles+1)},
		"too big": {BaseSHA: baseSHA, Files: []api.FileChange{
			{Path: "a", Mode: "100644", Content: base64.StdEncoding.EncodeToString(make([]byte, api.MaxChangesBytes/2+1))},
			{Path: "b", Mode: "100644", Content: base64.StdEncoding.EncodeToString(make([]byte, api.MaxChangesBytes/2+1))},
		}},
	} {
		if _, err := validateChanges(&c); err == nil {
			t.Errorf("%s: accepted", name)
		} else {
			wantKind(t, err, ErrInvalid)
		}
	}

	ok := api.Changes{BaseSHA: strings.ToUpper(baseSHA), Files: []api.FileChange{
		{Path: "bin/run", Mode: "100755", Content: b64("#!/bin/sh\n")},
		{Path: ".github/x.gitignore", Mode: "100644"}, // an empty file
		{Path: "docs/old.md", Deleted: true},
		{Path: "docs/latest", Mode: "120000", Content: b64("../README.md")},
	}}
	got, err := validateChanges(&ok)
	if err != nil || got.baseSHA != baseSHA || len(got.files) != 4 || string(got.files[0].content) != "#!/bin/sh\n" || len(got.files[1].content) != 0 ||
		got.files[3].mode != "120000" || string(got.files[3].content) != "../README.md" {
		t.Fatalf("valid changes = %+v, %v", got, err)
	}

	// Symbolic links must point somewhere inside the repository, resolved
	// from the link's own directory.
	link := func(path, target string) error {
		_, err := validateChanges(&api.Changes{BaseSHA: baseSHA, Files: []api.FileChange{{Path: path, Mode: "120000", Content: b64(target)}}})
		return err
	}
	for _, l := range [][2]string{
		{"a", "b"}, {"a", "."}, {"a", "dir/"}, {"a", "./b/./c"}, {"x/y/a", "../../b"}, {"x/a", "../x/../b"},
		{"x/a", "y/../../b"}, {"a", "..b"}, {"a", ".github/workflows"}, {"a", "naïve.txt"},
	} {
		if err := link(l[0], l[1]); err != nil {
			t.Errorf("link %s -> %s: %v", l[0], l[1], err)
		}
	}
	for _, l := range [][3]string{
		{"a", "", "has no target"},
		{"a", "/etc/passwd", "absolute"},
		{"a", "C:/Windows", "absolute"},
		{"a", "..", "outside"},
		{"a", "../b", "outside"},
		{"x/a", "../../b", "outside"},
		{"x/a", "y/../../../b", "outside"},
		{"x/y/a", "../../../etc/passwd", "outside"},
		{"a", ".git/config", ".git"},
		{"x/a", "../.GIT/hooks", ".git"},
		{"a", `..\b`, "backslash"},
		{"a", "b\x00c", "NUL"},
		{"a", strings.Repeat("b/", 2049), "longer than 4096"},
	} {
		if err := link(l[0], l[1]); err == nil || !strings.Contains(err.Error(), l[2]) {
			t.Errorf("link %s -> %q: %v, want an error about %q", l[0], l[1], err, l[2])
		} else {
			wantKind(t, err, ErrInvalid)
		}
	}

	// Diffs are kept up to 512 KiB, cut at a line break.
	if d, cut := clipDiff("+short\n"); d != "+short\n" || cut {
		t.Fatalf("short diff = %q, %v", d, cut)
	}
	long := strings.Repeat("+line\n", api.MaxDiffBytes/6+10)
	if d, cut := clipDiff(long); !cut || len(d) > api.MaxDiffBytes || len(d) < api.MaxDiffBytes-6 || !strings.HasSuffix(d, "+line\n") {
		t.Fatalf("clipped diff is %d bytes (cut %v), ending %q", len(d), cut, d[len(d)-20:])
	}
	oneLine := strings.Repeat("é", api.MaxDiffBytes) // no line breaks; don't split a character
	if d, cut := clipDiff(oneLine); !cut || len(d) > api.MaxDiffBytes || !utf8.ValidString(d) {
		t.Fatalf("clipped one-line diff is %d bytes, valid %v", len(d), utf8.ValidString(d))
	}
}

func TestDiffTruncatedInDetail(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	withRepo(t, s, aisha)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "big diff", "")
	c, _ := claim(t, s, r)
	ch := someChanges()
	ch.Diff = strings.Repeat("+line\n", api.MaxDiffBytes/6+10)
	if _, err := s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Changes: ch}); err != nil {
		t.Fatal(err)
	}
	a := taskDetail(t, s, aisha, task.Number).AttemptLog[0]
	if !a.DiffTruncated || len(a.Diff) > api.MaxDiffBytes || !strings.HasSuffix(a.Diff, "\n") {
		t.Fatalf("detail diff is %d bytes, truncated %v", len(a.Diff), a.DiffTruncated)
	}
}

// publishPR completes an attempt with changes and records its pull request.
func publishPR(t *testing.T, s *Store, r Runner, number int) Claim {
	t.Helper()
	ctx := context.Background()
	c, ok, err := s.ClaimTask(ctx, r, lease)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if _, err := s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Changes: someChanges()}); err != nil {
		t.Fatal(err)
	}
	if superseded, err := s.PROpened(ctx, c.AttemptID, number, "https://github.com/weekend-org/recipe-app/pull/"+strconv.Itoa(number), "jove/b"); err != nil || superseded {
		t.Fatalf("opened: superseded %v, %v", superseded, err)
	}
	return c
}

func TestPullRequestLifecycle(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	withRepo(t, s, aisha)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "Add search", "")
	publishPR(t, s, r, 1)

	apply := func(number int, state string) bool {
		t.Helper()
		ok, err := s.ApplyPRChange(ctx, PRChange{RepoID: 1001, Number: number, State: state})
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	// Someone else's pull request, or another repository's, is ignored.
	if apply(99, api.PRMerged) {
		t.Fatal("matched a pull request jove didn't open")
	}
	if ok, _ := s.ApplyPRChange(ctx, PRChange{RepoID: 5, Number: 1, State: api.PRMerged}); ok {
		t.Fatal("matched another repository's pull request")
	}

	// Closed without merging: the task fails, and says why.
	if !apply(1, api.PRClosed) {
		t.Fatal("didn't match jove's pull request")
	}
	d := taskDetail(t, s, aisha, task.Number)
	if d.Status != api.StatusFailed || d.PR.State != api.PRClosed || d.PR.Error != "the pull request was closed without merging" {
		t.Fatalf("closed: %s %+v", d.Status, d.PR)
	}
	// Reopened: back to review. Merged: done. Redeliveries change nothing.
	apply(1, api.PROpen)
	if d = taskDetail(t, s, aisha, task.Number); d.Status != api.StatusReview || d.PR.State != api.PROpen || d.PR.Error != "" {
		t.Fatalf("reopened: %s %+v", d.Status, d.PR)
	}
	apply(1, api.PRMerged)
	apply(1, api.PRMerged)
	d = taskDetail(t, s, aisha, task.Number)
	if d.Status != api.StatusDone || d.PR.State != api.PRMerged {
		t.Fatalf("merged: %s %+v", d.Status, d.PR)
	}
	var kinds []string
	for _, e := range d.History {
		kinds = append(kinds, e.Kind)
	}
	if got := strings.Join(kinds, " "); got != "task.created task.claimed task.completed task.pr_opened task.pr_closed task.pr_reopened task.pr_merged" {
		t.Fatalf("history = %s", got)
	}
}

func TestRetryKeepsTheOldPullRequest(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	withRepo(t, s, aisha)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "Add search", "")
	publishPR(t, s, r, 1)
	s.ApplyPRChange(ctx, PRChange{RepoID: 1001, Number: 1, State: api.PRClosed})
	if _, err := s.RetryTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number); err != nil {
		t.Fatal(err)
	}

	// While the new attempt runs, and after it fails, the old PR is shown.
	c, _ := claim(t, s, r)
	if d := taskDetail(t, s, aisha, task.Number); d.PR == nil || d.PR.Number != 1 || d.PR.State != api.PRClosed {
		t.Fatalf("running retry shows %+v", d.PR)
	}
	s.FailAttempt(ctx, r, c.AttemptID, api.FailRequest{Error: "nope"})
	if d := taskDetail(t, s, aisha, task.Number); d.PR == nil || d.PR.Number != 1 {
		t.Fatalf("failed retry shows %+v", d.PR)
	}

	// The old PR reopening doesn't touch the task; it isn't the task's PR's turn.
	s.RetryTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number)
	publishPR(t, s, r, 2)
	s.ApplyPRChange(ctx, PRChange{RepoID: 1001, Number: 1, State: api.PRMerged})
	d := taskDetail(t, s, aisha, task.Number)
	if d.Status != api.StatusReview || d.PR.Number != 2 || d.PR.State != api.PROpen {
		t.Fatalf("after an old PR merged: %s %+v", d.Status, d.PR)
	}
}

func TestPRFailedFailsTheTask(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	withRepo(t, s, aisha)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "Add search", "")
	c, _ := claim(t, s, r)
	s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Changes: someChanges()})
	if err := s.PRFailed(ctx, c.AttemptID, "jove lost access to weekend-org/recipe-app"); err != nil {
		t.Fatal(err)
	}
	d := taskDetail(t, s, aisha, task.Number)
	if d.Status != api.StatusFailed || d.PR.State != api.PRFailed || d.PR.Error != "jove lost access to weekend-org/recipe-app" {
		t.Fatalf("failed PR: %s %+v", d.Status, d.PR)
	}
	if ids, _ := s.OpeningPRs(ctx); len(ids) != 0 {
		t.Fatalf("still opening: %v", ids)
	}
	if _, err := s.RetryTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number); err != nil {
		t.Fatalf("a task whose PR failed can't be retried: %v", err)
	}

	// A task canceled before its PR opened isn't current any more.
	c, _ = claim(t, s, r)
	s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Changes: someChanges()})
	s.CancelTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number)
	if p, err := s.Publication(ctx, c.AttemptID); err != nil || p.Current || p.TaskStatus != api.StatusCanceled {
		t.Fatalf("canceled publication = %v %s, %v", p.Current, p.TaskStatus, err)
	}
}

func TestRequestChangesSupersedesJovesPR(t *testing.T) {
	// jove closes the superseded PR and records it, and GitHub's closed event
	// follows; or the event gets here first. Either way the task stays queued.
	for _, eventFirst := range []bool{false, true} {
		ctx := context.Background()
		s, aisha := setup(t)
		withRepo(t, s, aisha)
		r, _ := register(t, s, aisha, "macbook")
		task := addTask(t, s, aisha, "Add search", "")
		publishPR(t, s, r, 1)

		// Review reads the PR from the task: it's superseded, the task requeued.
		if _, err := s.RequestChanges(ctx, aisha, "weekend-hackers", "recipe-app", task.Number, api.CommentRequest{Body: "use a trie"}); err != nil {
			t.Fatal(err)
		}
		prs, err := s.SupersededPRs(ctx)
		if err != nil || len(prs) != 1 || prs[0].Number != 1 {
			t.Fatalf("superseded = %+v, %v", prs, err)
		}
		loc, ok, err := s.PRRepo(ctx, prs[0].TaskID, prs[0].Number)
		if err != nil || !ok || loc != (PRLocation{Repo: "weekend-org/recipe-app", RepoID: 1001, InstallationID: 200}) {
			t.Fatalf("PRRepo = %+v %v %v", loc, ok, err)
		}
		if _, ok, _ := s.PRRepo(ctx, prs[0].TaskID, 99); ok {
			t.Fatal("PRRepo found a pull request jove didn't open")
		}

		closedEvent := func() {
			t.Helper()
			if ok, err := s.ApplyPRChange(ctx, PRChange{RepoID: 1001, Number: 1, State: api.PRClosed}); !ok || err != nil {
				t.Fatalf("closed event: %v %v", ok, err)
			}
		}
		if eventFirst {
			closedEvent()
		}
		if err := s.PRSuperseded(ctx, prs[0].TaskID, 1); err != nil {
			t.Fatal(err)
		}
		if err := s.SupersededPRClosed(ctx, prs[0].ID); err != nil {
			t.Fatal(err)
		}
		if !eventFirst {
			closedEvent()
		}
		d := taskDetail(t, s, aisha, task.Number)
		if d.Status != api.StatusQueued || d.PR.State != api.PRClosed || d.PR.Error != prSuperseded {
			t.Fatalf("event first %v: %s %+v", eventFirst, d.Status, d.PR)
		}

		// The next attempt gets the feedback, and its PR replaces the old one.
		c, _ := claim(t, s, r)
		if c.Task.Number != task.Number || len(c.Feedback) != 1 || c.Feedback[0].Body != "use a trie" {
			t.Fatalf("next claim: #%d, feedback %+v", c.Task.Number, c.Feedback)
		}
		s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Changes: someChanges()})
		if d := taskDetail(t, s, aisha, task.Number); d.Status != api.StatusReview || d.PR.State != api.PROpening || d.PR.Number != 0 {
			t.Fatalf("next attempt: %s %+v", d.Status, d.PR)
		}
	}
}

func TestChangesRequestedWhileOpening(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	withRepo(t, s, aisha)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "Add search", "")
	c, _ := claim(t, s, r)
	s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Changes: someChanges()})
	if _, err := s.RequestChanges(ctx, aisha, "weekend-hackers", "recipe-app", task.Number, api.CommentRequest{Body: "wait"}); err != nil {
		t.Fatal(err)
	}
	p, err := s.Publication(ctx, c.AttemptID)
	if err != nil || p.Current || p.TaskStatus != api.StatusQueued {
		t.Fatalf("publication = %v %s, %v", p.Current, p.TaskStatus, err)
	}
	// If jove was already opening it, the new PR is queued to be closed.
	superseded, err := s.PROpened(ctx, c.AttemptID, 5, "https://github.com/weekend-org/recipe-app/pull/5", "jove/recipe-app-1")
	if err != nil || !superseded {
		t.Fatalf("PROpened = %v, %v", superseded, err)
	}
	prs, _ := s.SupersededPRs(ctx)
	if len(prs) != 2 || prs[0].Number != 0 || prs[1].Number != 5 || prs[1].Branch != "jove/recipe-app-1" {
		t.Fatalf("superseded = %+v", prs)
	}
}
