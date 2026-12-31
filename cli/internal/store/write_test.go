package store_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
)

// must fails the test through a panic, because Go passes multiple results only as the sole arguments of a call.
func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func failsWith(t *testing.T, err error, pattern string) {
	t.Helper()
	if err == nil || !regexp.MustCompile(pattern).MatchString(err.Error()) {
		t.Fatalf("error %v, want %s", err, pattern)
	}
}

func equal(t *testing.T, actual, expected any) {
	t.Helper()
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("got %#v, want %#v", actual, expected)
	}
}

func readState(t *testing.T, directory string) doc.Doc {
	t.Helper()
	return must(store.ReadState(directory))
}

func create(t *testing.T, home fixture.Home, input store.TaskInput) string {
	t.Helper()
	return must(createTask(home, input, time.Now()))
}

func createTask(home fixture.Home, input store.TaskInput, now time.Time) (string, error) {
	if input.Description == "" {
		input.Description = "Echo service!\nIn Go"
	}
	if input.SourceDir == "" {
		input.SourceDir = home.SourceDir
	}
	return store.CreateTask(home.ProjectsDir, input, now)
}

func manual() *bool { return new(bool) }

func pasted(name, text string) store.Attachment {
	return store.Attachment{Name: name, Data: []byte(text)}
}

func writeSource(t *testing.T, home fixture.Home, name, text string) store.Attachment {
	file := filepath.Join(home.SourceDir, name)
	fixture.WriteFile(t, file, text)
	return store.Attachment{Name: filepath.Base(name), Path: file}
}

func attachmentsOf(t *testing.T, taskDir string) [][2]string {
	t.Helper()
	directory := filepath.Join(taskDir, "attachments")
	entries := must(os.ReadDir(directory))
	files := [][2]string{}
	for _, entry := range entries {
		files = append(files, [2]string{entry.Name(), string(must(os.ReadFile(filepath.Join(directory, entry.Name()))))})
	}
	return files
}

func list(values ...any) []any { return append([]any{}, values...) }

func TestCreatesATaskWithReadableIDInTheProjectOfItsPath(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := must(createTask(home, store.TaskInput{}, createdAt))
	project := listProjects(t, home.ProjectsDir)[0]
	equal(t, project["path"], home.SourceDir)
	if !regexp.MustCompile(`^my-service-[0-9a-f]{8}$`).MatchString(filepath.Base(doc.Str(project, "dir"))) {
		t.Fatalf("project directory %v", project["dir"])
	}
	equal(t, taskDir, filepath.Join(doc.Str(project, "dir"), "tasks", "20260102-030405-echo-service"))
	task := store.ProjectTasks(project)[0]
	equal(t, task["dir"], taskDir)
	equal(t, task["title"], "Echo service!")
	equal(t, task["description"], "Echo service!\nIn Go")
	equal(t, task["status"], "idle")
	equal(t, task["createdAt"], "2026-01-02T03:04:05.000Z")
	equal(t, must(store.SourceDirOf(taskDir)), home.SourceDir)
}

func TestDraftBecomesANormalTaskOnceAndKeepsItsContent(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{Draft: true, Auto: manual(), RequireReview: true, Attachments: []store.Attachment{pasted("notes.txt", "notes")}})
	draft := readState(t, taskDir)
	equal(t, draft["status"], "draft")
	equal(t, draft["requireReview"], true)
	equal(t, draft["auto"], false)
	equal(t, store.ProjectTasks(listProjects(t, home.ProjectsDir)[0])[0]["status"], "draft")
	must(store.ImplementDraft(taskDir))
	expected := doc.Copy(draft)
	expected["status"] = "idle"
	equal(t, readState(t, taskDir), expected)
	_, err := store.ImplementDraft(taskDir)
	failsWith(t, err, "not a draft")
}

func TestChangesTheDescriptionAndTitleOfADraftButNotItsIDAndDirectory(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{Draft: true, Attachments: []store.Attachment{pasted("notes.txt", "notes")}})
	draft := readState(t, taskDir)
	must(store.DescribeDraft(taskDir, "\n  Ping service \nIn Rust\n\n"))
	expected := doc.Copy(draft)
	expected["title"], expected["description"] = "Ping service", "Ping service \nIn Rust"
	equal(t, readState(t, taskDir), expected)
	task := store.ProjectTasks(listProjects(t, home.ProjectsDir)[0])[0]
	equal(t, task["dir"], taskDir)
	equal(t, task["title"], "Ping service")
}

func TestBlankDescriptionOfADraftIsRejectedAndTheLastOneIsKept(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Draft: true})
	draft := readState(t, taskDir)
	for _, blank := range []string{"", " \n\t"} {
		_, err := store.DescribeDraft(taskDir, blank)
		failsWith(t, err, "Description is empty")
	}
	equal(t, readState(t, taskDir), draft)
}

func TestOnlyADraftCanBeDescribedOrImplemented(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	for _, status := range []string{"idle", "running", "interrupted", "failed"} {
		state := must(store.SetState(taskDir, doc.Doc{"status": status}))
		_, err := store.DescribeDraft(taskDir, "Ping service")
		failsWith(t, err, "not a draft")
		_, err = store.ImplementDraft(taskDir)
		failsWith(t, err, "not a draft")
		assertJSON(t, readState(t, taskDir), string(must(doc.Marshal(state))))
	}
}

func TestDifferentSpellingsOfAPathAreOneProject(t *testing.T) {
	home := fixture.NewHome(t)
	link := filepath.Join(home.Root, "link")
	fixture.Must(t, os.Symlink(home.SourceDir, link))
	create(t, home, store.TaskInput{Description: "a"})
	create(t, home, store.TaskInput{Description: "b", SourceDir: home.SourceDir + "/"})
	create(t, home, store.TaskInput{Description: "c", SourceDir: link})
	projects := listProjects(t, home.ProjectsDir)
	equal(t, len(projects), 1)
	equal(t, len(store.ProjectTasks(projects[0])), 3)
}

func TestSameDirectoryNameInDifferentPlacesMeansDifferentProjectsLastUsedFirst(t *testing.T) {
	home := fixture.NewHome(t)
	other := filepath.Join(home.Root, "nested", "my-service")
	fixture.Must(t, os.MkdirAll(other, 0o755))
	at := func(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }
	paths := func() []any { return field(listProjects(t, home.ProjectsDir), "path") }
	must(createTask(home, store.TaskInput{Description: "x"}, at(1)))
	must(createTask(home, store.TaskInput{Description: "x", SourceDir: other}, at(2)))
	equal(t, paths(), list(other, home.SourceDir))
	must(createTask(home, store.TaskInput{Description: "x"}, at(3)))
	equal(t, paths(), list(home.SourceDir, other))
}

func TestNewTaskKeepsTheProjectState(t *testing.T) {
	home := fixture.NewHome(t)
	create(t, home, store.TaskInput{Description: "a"})
	must(store.SetState(doc.Str(listProjects(t, home.ProjectsDir)[0], "dir"), doc.Doc{"collapsed": true}))
	create(t, home, store.TaskInput{Description: "b"})
	equal(t, listProjects(t, home.ProjectsDir)[0]["collapsed"], true)
}

func writeNewProject(t *testing.T, home fixture.Home, content doc.Doc) string {
	projectDir := must(store.CreateProject(home.ProjectsDir, home.SourceDir))
	fixture.WriteJSON(t, store.NewProjectFileOf(projectDir), content)
	return projectDir
}

func TestProjectWithoutANewProjectFileGetsNoTask(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := must(store.CreateProject(home.ProjectsDir, home.SourceDir))
	equal(t, must(store.CreateNewProjectTask(home.ProjectsDir, projectDir, time.Now())), "")
	equal(t, len(store.ProjectTasks(listProjects(t, home.ProjectsDir)[0])), 0)
}

func TestNewProjectFileCreatesOneManualTaskWithTheBriefAttached(t *testing.T) {
	home := fixture.NewHome(t)
	fixture.Must(t, store.UpdateSettings(home.Root, doc.Doc{"requireReview": true}))
	fixture.WriteFile(t, filepath.Join(home.SourceDir, "brief.pdf"), "brief")
	projectDir := writeNewProject(t, home, doc.Doc{"description": "Implement my-service\nAn echo API", "files": list("brief.pdf")})

	taskDir := must(store.CreateNewProjectTask(home.ProjectsDir, projectDir, time.Now()))
	equal(t, store.ProjectDirOf(taskDir), projectDir)
	state := readState(t, taskDir)
	equal(t, state["title"], "Implement my-service")
	equal(t, state["requireReview"], true)
	equal(t, state["auto"], false)
	equal(t, state["status"], "idle")
	equal(t, state["attachments"], list("brief.pdf"))
	equal(t, string(must(os.ReadFile(must(store.AttachmentPath(taskDir, "brief.pdf"))))), "brief")
	equal(t, readState(t, projectDir)["newProjectTask"], filepath.Base(taskDir))

	equal(t, must(store.CreateNewProjectTask(home.ProjectsDir, projectDir, time.Now())), "")
	equal(t, len(store.ProjectTasks(listProjects(t, home.ProjectsDir)[0])), 1)
}

func TestNewProjectTaskGetsTheProjectSpecAttachedFirstUnderAFixedName(t *testing.T) {
	home := fixture.NewHome(t)
	fixture.WriteFile(t, filepath.Join(home.SourceDir, "project-spec.md"), "brief")
	projectDir := writeNewProject(t, home, doc.Doc{"description": "Implement my-service", "files": list("project-spec.md")})
	fixture.WriteFile(t, filepath.Join(projectDir, "spec.md"), "# my-service")

	taskDir := must(store.CreateNewProjectTask(home.ProjectsDir, projectDir, time.Now()))
	equal(t, readState(t, taskDir)["attachments"], list("project-spec.md", "project-spec-2.md"))
	equal(t, string(must(os.ReadFile(must(store.AttachmentPath(taskDir, "project-spec.md"))))), "# my-service")
	equal(t, string(must(os.ReadFile(must(store.AttachmentPath(taskDir, "project-spec-2.md"))))), "brief")
}

func TestNewProjectTaskGetsAJSONProjectSpecUnderItsExtension(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := writeNewProject(t, home, doc.Doc{"description": "Implement my-service"})
	brief := `{"questions":[{"id":"Q1","status":"open"}]}`
	fixture.WriteFile(t, store.SpecOf(projectDir), brief)

	taskDir := must(store.CreateNewProjectTask(home.ProjectsDir, projectDir, time.Now()))
	equal(t, string(must(os.ReadFile(must(store.AttachmentPath(taskDir, "project-spec.json"))))), brief)
}

func TestNewProjectFileMayNameOnlyFilesInsideTheProject(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := writeNewProject(t, home, doc.Doc{"description": "Implement my-service", "files": list("../outside.txt")})
	_, err := store.CreateNewProjectTask(home.ProjectsDir, projectDir, time.Now())
	failsWith(t, err, "outside the project")
	equal(t, readState(t, projectDir)["newProjectTask"], nil)
}

func TestSettingsSurvivePartialUpdates(t *testing.T) {
	home := filepath.Join(fixture.NewHome(t).Root, "home")
	for _, change := range []doc.Doc{
		{"auto": false}, {"hideCompleted": true}, {"hideSubTaskDetails": true}, {"hideEmptyColumns": false},
		{"logOpen": false, "logHeight": 300},
	} {
		fixture.Must(t, store.UpdateSettings(home, change))
	}
	assertJSON(t, must(store.ReadSettings(home)), `{
		"auto": false, "requireReview": false, "featureBranch": false, "createPullRequest": false, "hideCompleted": true,
		"hideSubTaskDetails": true, "hideEmptyColumns": false, "logOpen": false, "logHeight": 300
	}`)
}

func TestUpdatingSettingsSavesTheConvertedShowSubTaskDetails(t *testing.T) {
	home := fixture.NewHome(t).Root
	file := filepath.Join(home, "state.json")
	for _, show := range []bool{true, false} {
		fixture.WriteJSON(t, file, doc.Doc{"showSubTaskDetails": show})
		fixture.Must(t, store.UpdateSettings(home, doc.Doc{"auto": false}))
		saved := fixture.ReadJSON(t, file)
		equal(t, saved["hideSubTaskDetails"], !show)
		if _, ok := saved["showSubTaskDetails"]; ok {
			t.Fatal("showSubTaskDetails is saved")
		}
	}
}

func TestRejectsInvalidInput(t *testing.T) {
	home := fixture.NewHome(t)
	_, err := createTask(home, store.TaskInput{Description: " "}, time.Now())
	failsWith(t, err, "Description is empty")
	_, err = createTask(home, store.TaskInput{SourceDir: "relative"}, time.Now())
	failsWith(t, err, "absolute")
	_, err = createTask(home, store.TaskInput{SourceDir: "/no/such/dir"}, time.Now())
	failsWith(t, err, "Not a directory")
	equal(t, len(listProjects(t, home.ProjectsDir)), 0)
}

func TestCopiesAttachedFilesAndWritesPastedOnesToTheTask(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{Attachments: []store.Attachment{writeSource(t, home, "notes.txt", "notes"), pasted("image.png", "pixels")}})
	equal(t, attachmentsOf(t, taskDir), [][2]string{{"image.png", "pixels"}, {"notes.txt", "notes"}})
	equal(t, readState(t, taskDir)["attachments"], list("notes.txt", "image.png"))
	equal(t, must(store.AttachmentPaths(taskDir)), []string{
		filepath.Join(taskDir, "attachments", "notes.txt"), filepath.Join(taskDir, "attachments", "image.png"),
	})
	equal(t, string(must(os.ReadFile(filepath.Join(home.SourceDir, "notes.txt")))), "notes")
}

func TestTaskWithoutAttachmentsHasNoDirectoryForThemAndNoneToFind(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	if _, err := os.Stat(filepath.Join(taskDir, "attachments")); err == nil {
		t.Fatal("attachments directory exists")
	}
	equal(t, must(store.AttachmentPaths(taskDir)), []string{})
	_, err := store.AttachmentPath(taskDir, "notes.txt")
	failsWith(t, err, "Unknown attachment")
	fixture.UpdateState(t, taskDir, doc.Doc{"attachments": nil})
	_, err = store.AttachmentPath(taskDir, "notes.txt")
	failsWith(t, err, "Unknown attachment")
}

func TestFindsTheFileOfAnAttachmentOnlyByItsNameInTheTask(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Attachments: []store.Attachment{pasted("notes.txt", "notes"), pasted("gone.txt", "gone")}})
	fixture.Must(t, os.Remove(filepath.Join(taskDir, "attachments", "gone.txt")))
	fixture.WriteFile(t, filepath.Join(taskDir, "attachments", "other.txt"), "not attached")
	equal(t, must(store.AttachmentPath(taskDir, "notes.txt")), filepath.Join(taskDir, "attachments", "notes.txt"))
	_, err := store.AttachmentPath(taskDir, "other.txt")
	failsWith(t, err, `Unknown attachment: other\.txt`)
	_, err = store.AttachmentPath(taskDir, "../state.json")
	failsWith(t, err, "Unknown attachment")
	_, err = store.AttachmentPath(taskDir, "gone.txt")
	failsWith(t, err, `File not found: .*gone\.txt`)
}

func TestOpensTheOriginalOfAnAttachedFileBeforeTheTaskExists(t *testing.T) {
	home := fixture.NewHome(t)
	attachment := writeSource(t, home, "notes.txt", "notes")
	equal(t, must(store.UnsavedAttachmentPath(attachment)), attachment.Path)
	fixture.Must(t, os.Remove(attachment.Path))
	_, err := store.UnsavedAttachmentPath(attachment)
	failsWith(t, err, `File not found: .*notes\.txt`)
	_, err = store.UnsavedAttachmentPath(store.Attachment{Name: "source", Path: home.SourceDir})
	failsWith(t, err, "Only files can be attached")
}

func TestOpensPastedDataAsASeparateTemporaryCopyWithASafeName(t *testing.T) {
	var copies []string
	for _, name := range []string{"image.png", "image.png", "../../evil.png"} {
		copies = append(copies, must(store.UnsavedAttachmentPath(pasted(name, "pixels"))))
	}
	defer func() {
		for _, copied := range copies {
			os.RemoveAll(filepath.Dir(copied))
		}
	}()
	names := []string{}
	for _, copied := range copies {
		names = append(names, filepath.Base(copied))
		equal(t, filepath.Dir(filepath.Dir(copied)), filepath.Clean(os.TempDir()))
		equal(t, string(must(os.ReadFile(copied))), "pixels")
	}
	equal(t, names, []string{"image.png", "image.png", "evil.png"})
	equal(t, len(slices.Compact(slices.Sorted(slices.Values(copies)))), len(copies))
}

func TestAttachmentsWithEqualNamesGetAFreeSuffix(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{Attachments: []store.Attachment{
		writeSource(t, home, "a/image.png", "1"),
		pasted("image-2.png", "2"),
		writeSource(t, home, "b/image.png", "3"),
		pasted("image.png", "4"),
		pasted("LICENSE", "5"),
		pasted("LICENSE", "6"),
		pasted(".env", "7"),
		pasted(".env", "8"),
	}})
	equal(t, readState(t, taskDir)["attachments"], list("image.png", "image-2.png", "image-3.png", "image-4.png", "LICENSE", "LICENSE-2", ".env", ".env-2"))
	texts := []string{}
	for _, file := range attachmentsOf(t, taskDir) {
		texts = append(texts, file[1])
	}
	slices.Sort(texts)
	equal(t, texts, []string{"1", "2", "3", "4", "5", "6", "7", "8"})
}

func TestAttachmentsWhoseNamesDifferOnlyInCaseDoNotOverwriteEachOther(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Attachments: []store.Attachment{pasted("Image.png", "1"), pasted("image.png", "2")}})
	equal(t, len(attachmentsOf(t, taskDir)), 2)
}

func TestAttachmentNamesCannotLeaveTheAttachmentsDirectoryOrBreakLines(t *testing.T) {
	names := []string{"../../evil.txt", "/etc/passwd", "..", "", "two\nlines.txt", "/"}
	attachments := []store.Attachment{}
	for _, name := range names {
		attachments = append(attachments, pasted(name, "x"))
	}
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Attachments: attachments})
	equal(t, readState(t, taskDir)["attachments"], list("evil.txt", "passwd", "attachment", "attachment-2", "two-lines.txt", "attachment-3"))
	equal(t, len(attachmentsOf(t, taskDir)), len(names))
}

func TestFolderOrMissingFileIsRejectedBeforeAnythingIsCreated(t *testing.T) {
	home := fixture.NewHome(t)
	missing := store.Attachment{Name: "gone.txt", Path: filepath.Join(home.SourceDir, "gone.txt")}
	valid := writeSource(t, home, "notes.txt", "notes")
	_, err := createTask(home, store.TaskInput{Attachments: []store.Attachment{valid, missing}}, time.Now())
	failsWith(t, err, `File not found: .*gone\.txt`)
	_, err = createTask(home, store.TaskInput{Attachments: []store.Attachment{valid, {Name: "source", Path: home.SourceDir}}}, time.Now())
	failsWith(t, err, "Only files can be attached")
	equal(t, len(listProjects(t, home.ProjectsDir)), 0)
}

func TestFailureToSaveAnAttachmentLeavesNoTaskDirectory(t *testing.T) {
	home := fixture.NewHome(t)
	_, err := createTask(home, store.TaskInput{Attachments: []store.Attachment{pasted("ok.txt", "ok"), {Name: "broken.txt"}}}, time.Now())
	failsWith(t, err, "data")
	project := listProjects(t, home.ProjectsDir)[0]
	equal(t, len(must(os.ReadDir(filepath.Join(doc.Str(project, "dir"), "tasks")))), 0)
}

func TestAttachesFilesToADraftAlsoToOneThatHasSomeAlready(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{Draft: true})
	draft := readState(t, taskDir)
	must(store.AttachToDraft(taskDir, []store.Attachment{writeSource(t, home, "a/notes.txt", "1"), pasted("image.png", "2")}))
	must(store.AttachToDraft(taskDir, []store.Attachment{writeSource(t, home, "b/notes.txt", "3"), pasted("../image.png", "4")}))
	attachments := list("notes.txt", "image.png", "notes-2.txt", "image-2.png")
	expected := doc.Copy(draft)
	expected["attachments"] = attachments
	equal(t, readState(t, taskDir), expected)
	equal(t, attachmentsOf(t, taskDir), [][2]string{{"image-2.png", "4"}, {"image.png", "2"}, {"notes-2.txt", "3"}, {"notes.txt", "1"}})
}

func TestAttachingAFileAgainWhoseCopyWasDeletedListsItOnce(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Draft: true, Attachments: []store.Attachment{pasted("notes.txt", "old")}})
	fixture.Must(t, os.Remove(filepath.Join(taskDir, "attachments", "notes.txt")))
	must(store.AttachToDraft(taskDir, []store.Attachment{pasted("notes.txt", "new")}))
	equal(t, readState(t, taskDir)["attachments"], list("notes.txt"))
	equal(t, attachmentsOf(t, taskDir), [][2]string{{"notes.txt", "new"}})
}

func TestRemovesOnlyTheCopyOfAnAttachmentFromADraft(t *testing.T) {
	home := fixture.NewHome(t)
	source := writeSource(t, home, "notes.txt", "notes")
	taskDir := create(t, home, store.TaskInput{Draft: true, Attachments: []store.Attachment{source, pasted("image.png", "pixels")}})
	must(store.DetachFromDraft(taskDir, "notes.txt"))
	equal(t, readState(t, taskDir)["attachments"], list("image.png"))
	equal(t, attachmentsOf(t, taskDir), [][2]string{{"image.png", "pixels"}})
	equal(t, string(must(os.ReadFile(source.Path))), "notes")
}

func TestOnlyListedAttachmentsCanBeRemovedFromADraft(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Draft: true, Attachments: []store.Attachment{pasted("notes.txt", "notes")}})
	fixture.WriteFile(t, filepath.Join(taskDir, "attachments", "other.txt"), "not attached")
	for _, name := range []string{"other.txt", "../state.json", ""} {
		_, err := store.DetachFromDraft(taskDir, name)
		failsWith(t, err, "Unknown attachment")
	}
	equal(t, readState(t, taskDir)["attachments"], list("notes.txt"))
	equal(t, attachmentsOf(t, taskDir), [][2]string{{"notes.txt", "notes"}, {"other.txt", "not attached"}})
}

func TestAttachmentWhoseCopyIsGoneCanBeRemovedFromADraft(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Draft: true, Attachments: []store.Attachment{pasted("gone.txt", "gone")}})
	fixture.Must(t, os.Remove(filepath.Join(taskDir, "attachments", "gone.txt")))
	must(store.DetachFromDraft(taskDir, "gone.txt"))
	equal(t, readState(t, taskDir)["attachments"], list())
}

func TestFilesOfATaskThatIsNotADraftCannotBeChanged(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Draft: true, Attachments: []store.Attachment{pasted("notes.txt", "notes")}})
	must(store.ImplementDraft(taskDir))
	for _, status := range []string{"idle", "running", "failed", "interrupted"} {
		must(store.SetState(taskDir, doc.Doc{"status": status}))
		state := readState(t, taskDir)
		_, err := store.AttachToDraft(taskDir, []store.Attachment{pasted("image.png", "pixels")})
		failsWith(t, err, "not a draft")
		_, err = store.DetachFromDraft(taskDir, "notes.txt")
		failsWith(t, err, "not a draft")
		equal(t, readState(t, taskDir), state)
	}
	equal(t, attachmentsOf(t, taskDir), [][2]string{{"notes.txt", "notes"}})
}

func TestRejectedOrFailedFilesLeaveADraftAsItWas(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{Draft: true, Attachments: []store.Attachment{pasted("notes.txt", "notes")}})
	draft := readState(t, taskDir)
	valid := writeSource(t, home, "valid.txt", "valid")
	failures := []struct {
		attachment store.Attachment
		message    string
	}{
		{store.Attachment{Name: "gone.txt", Path: filepath.Join(home.SourceDir, "gone.txt")}, `File not found: .*gone\.txt`},
		{store.Attachment{Name: "source", Path: home.SourceDir}, "Only files can be attached"},
		{store.Attachment{Name: "broken.txt"}, "data"},
	}
	for _, failure := range failures {
		_, err := store.AttachToDraft(taskDir, []store.Attachment{valid, failure.attachment})
		failsWith(t, err, failure.message)
		equal(t, readState(t, taskDir), draft)
		equal(t, attachmentsOf(t, taskDir), [][2]string{{"notes.txt", "notes"}})
	}
}

func TestFilesAndStateOfADraftStayConsistentWhenOneOfThemCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Draft: true, Attachments: []store.Attachment{pasted("notes.txt", "notes")}})
	draft := readState(t, taskDir)
	withReadOnly := func(directory string, action func() error) {
		fixture.Must(t, os.Chmod(directory, 0o555))
		err := action()
		fixture.Must(t, os.Chmod(directory, 0o755))
		failsWith(t, err, "permission denied")
		equal(t, readState(t, taskDir), draft)
		equal(t, attachmentsOf(t, taskDir), [][2]string{{"notes.txt", "notes"}})
	}
	withReadOnly(taskDir, func() error {
		_, err := store.AttachToDraft(taskDir, []store.Attachment{pasted("image.png", "pixels")})
		return err
	})
	withReadOnly(taskDir, func() error { _, err := store.DetachFromDraft(taskDir, "notes.txt"); return err })
	withReadOnly(filepath.Join(taskDir, "attachments"), func() error { _, err := store.DetachFromDraft(taskDir, "notes.txt"); return err })
}

func reply(taskDir, subTaskID, kind, text string) error {
	_, err := store.AddReply(taskDir, store.Reply{SubTaskID: subTaskID, Kind: kind, Text: text}, nowMs())
	return err
}

func TestAcceptsOnlyTheReplyThatTheSubTaskWaitsFor(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "clarify"})
	failsWith(t, reply(taskDir, "a", "approve", ""), "does not need")
	failsWith(t, reply(taskDir, "a", "answer", " "), "empty")
	failsWith(t, reply(taskDir, "b", "answer", "x"), "Unknown")
	fixture.Must(t, reply(taskDir, "a", "answer", "yes"))
	equal(t, subTasks(t, taskDir)[0]["replyPending"], true)
	equal(t, doc.Objects(doc.List(readState(t, taskDir), "replies"))[0]["start"], false)
	failsWith(t, reply(taskDir, "a", "answer", "again"), "not processed")
}

func TestStartIsAcceptedOnlyInTodoAndNeedsNoText(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "done"})
	fixture.Must(t, reply(taskDir, "a", "start", ""))
	failsWith(t, reply(taskDir, "b", "start", ""), "does not need")
	replies := doc.Objects(doc.List(readState(t, taskDir), "replies"))
	equal(t, len(replies), 1)
	equal(t, replies[0]["subTaskId"], "a")
	if _, ok := replies[0]["start"]; ok {
		t.Fatal("start reply has a start decision")
	}
}

func replyPairs(t *testing.T, taskDir string, keys ...string) [][]any {
	pairs := [][]any{}
	for _, reply := range doc.Objects(doc.List(readState(t, taskDir), "replies")) {
		pair := []any{}
		for _, key := range keys {
			pair = append(pair, reply[key])
		}
		pairs = append(pairs, pair)
	}
	return pairs
}

func TestStartAllRequestsEveryTodoOnceAndSwitchesToAuto(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Auto: manual()})
	equal(t, readState(t, taskDir)["auto"], false)
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "todo"})
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "clarify"})
	fixture.Must(t, reply(taskDir, "a", "start", ""))
	must(store.StartAll(taskDir))
	equal(t, readState(t, taskDir)["auto"], true)
	equal(t, replyPairs(t, taskDir, "subTaskId", "kind"), [][]any{{"a", "start"}, {"b", "start"}})
}

func TestClarifyAgainIsQueuedOnceAndOnlyForATaskWithTodoOrClarify(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Auto: manual()})
	queue := func() [][]any { return replyPairs(t, taskDir, "kind", "status") }
	_, err := store.RequestClarification(taskDir, nowMs())
	failsWith(t, err, "No sub-task to clarify again")
	for _, state := range []string{"in_progress", "review", "done"} {
		fixture.WriteSubTask(t, taskDir, state, doc.Doc{"state": state})
	}
	_, err = store.RequestClarification(taskDir, nowMs())
	failsWith(t, err, "No sub-task to clarify again")
	equal(t, queue(), [][]any{})

	for _, state := range []string{"todo", "clarify"} {
		must(store.SetState(taskDir, doc.Doc{"replies": list()}))
		fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": state})
		must(store.RequestClarification(taskDir, nowMs()))
		must(store.RequestClarification(taskDir, nowMs()))
		equal(t, queue(), [][]any{{"clarify-again", "queued"}})
	}

	for _, subTask := range subTasks(t, taskDir) {
		if subTask["id"] == "a" {
			equal(t, []any{subTask["replyPending"], subTask["started"]}, list(false, false))
		}
	}
	equal(t, len(store.StartDecisions(readState(t, taskDir))), 0)

	must(store.UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		return doc.Doc{"replies": store.MoveReplies(doc.List(state, "replies"), "queued", "handled")}
	}))
	must(store.RequestClarification(taskDir, nowMs()))
	equal(t, queue(), [][]any{{"clarify-again", "handled"}, {"clarify-again", "queued"}})
}

func TestAnswerLeavesTheSubTaskUnstartedAlsoInAutoMode(t *testing.T) {
	for _, auto := range []bool{true, false} {
		taskDir := create(t, fixture.NewHome(t), store.TaskInput{Auto: &auto})
		fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "clarify"})
		fixture.Must(t, reply(taskDir, "a", "answer", "Q1: Go"))
		fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
		equal(t, subTasks(t, taskDir)[0]["started"], false)
	}
}

func TestChangesOnlyTheDescriptionOfASubTask(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	content := doc.Doc{"title": "A", "description": "Old", "state": "todo", "complexity": "unknown", "dependsOn": list("b"), "extra": doc.Doc{"kept": true}}
	file := fixture.WriteSubTask(t, taskDir, "a", content)
	state := readState(t, taskDir)
	fixture.Must(t, store.DescribeSubTask(taskDir, "a", "\n New brief\nVerify: run it \n"))
	expected := doc.Copy(content)
	expected["description"] = "New brief\nVerify: run it"
	assertJSON(t, fixture.ReadJSON(t, file), string(must(doc.Marshal(expected))))
	equal(t, readState(t, taskDir), state)
}

func TestDescriptionOfASubTaskCannotBeChangedToBlankAfterTodoAfterTheTaskStartedOrWhileAReplyIsPending(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	states := []string{"todo", "clarify", "in_progress", "review", "done"}
	for _, state := range states {
		fixture.WriteSubTask(t, taskDir, state, doc.Doc{"state": state, "description": "Old"})
	}
	for _, blank := range []string{"", " \n\t"} {
		failsWith(t, store.DescribeSubTask(taskDir, "todo", blank), "Description is empty")
	}
	failsWith(t, store.DescribeSubTask(taskDir, "unknown", "New"), "Unknown sub-task")
	for _, state := range states[1:] {
		failsWith(t, store.DescribeSubTask(taskDir, state, "New"), "not in To do")
	}
	failsWith(t, store.DescribeSubTask(taskDir, "todo", "New"), "started already")
	for _, state := range states[2:] {
		fixture.WriteSubTask(t, taskDir, state, doc.Doc{"state": "todo", "description": "Old"})
	}
	fixture.Must(t, reply(taskDir, "todo", "start", ""))
	failsWith(t, store.DescribeSubTask(taskDir, "todo", "New"), "not processed")
	for _, subTask := range subTasks(t, taskDir) {
		equal(t, subTask["description"], "Old")
	}
}

func TestInterruptedRunDoesNotMakeAProcessedReplyPendingAgain(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
	fixture.Must(t, reply(taskDir, "a", "start", ""))
	equal(t, subTasks(t, taskDir)[0]["replyPending"], true)
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress"})
	equal(t, subTasks(t, taskDir)[0]["replyPending"], false)
}

func TestStopMarksOfSubTasksInProgress(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	for _, id := range []string{"a", "b"} {
		fixture.WriteSubTask(t, taskDir, id, doc.Doc{"state": "in_progress"})
	}
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo"})
	stopped := func() []any { return idsWhere(subTasks(t, taskDir), "stopped") }
	equal(t, stopped(), list("a", "b"))
	must(store.SetState(taskDir, doc.Doc{"status": "running"}))
	equal(t, stopped(), list())
	must(store.MarkStopped(taskDir, []string{"a"}))
	equal(t, stopped(), list("a"))
	must(store.MarkAllStopped(taskDir))
	equal(t, stopped(), list("a", "b"))
	equal(t, readState(t, taskDir)["stoppedSubTasks"], list("a", "b"))
	must(store.ResumeAllStopped(taskDir))
	equal(t, stopped(), list())
}

func TestOnlyAStoppedSubTaskCanBeResumedWhichIsPendingUntilItIsSent(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Auto: manual()})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress"})
	resume := func() error { return reply(taskDir, "a", "resume", "") }
	flags := func() []any {
		subTask := subTasks(t, taskDir)[0]
		return list(subTask["replyPending"], subTask["stopped"])
	}
	must(store.SetState(taskDir, doc.Doc{"status": "running"}))
	failsWith(t, resume(), "not stopped")
	must(store.MarkStopped(taskDir, []string{"a"}))
	fixture.Must(t, resume())
	equal(t, readState(t, taskDir)["stoppedSubTasks"], list())
	equal(t, len(store.StartDecisions(readState(t, taskDir))), 0)
	equal(t, flags(), list(true, false))
	failsWith(t, resume(), "not processed")
	must(store.UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		return doc.Doc{"replies": store.MoveReplies(doc.List(state, "replies"), "queued", "sent")}
	}))
	equal(t, flags(), list(false, false))

	must(store.MarkStopped(taskDir, []string{"a"}))
	equal(t, replyPairs(t, taskDir, "status"), [][]any{{"handled"}})
	equal(t, flags()[1], true)
}

func TestMarkOfAStoppedSubTaskExpiresWhenItLeavesInProgress(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	for _, id := range []string{"a", "b", "c"} {
		fixture.WriteSubTask(t, taskDir, id, doc.Doc{"state": "in_progress"})
	}
	must(store.MarkAllStopped(taskDir))
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "review"})
	fixture.WriteSubTask(t, taskDir, "b", "{ broken")
	equal(t, must(store.StillStopped(taskDir)), []string{"b", "c"})
}

func TestRecordsTheCreationTimeOfNewSubTasksOnceAlsoOfAFileThatIsNotValidYet(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	first, second := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), time.Date(2026, 1, 3, 3, 4, 5, 0, time.UTC)
	fixture.SetModified(t, fixture.WriteSubTask(t, taskDir, "old", doc.Doc{"state": "todo", "createdAt": 1}), first)
	knownIDs := must(store.ListSubTaskIDs(taskDir))
	fixture.SetModified(t, fixture.WriteSubTask(t, taskDir, "constructor", "{"), first)
	fixture.Must(t, store.RecordNewSubTasks(taskDir, knownIDs))
	fixture.SetModified(t, fixture.WriteSubTask(t, taskDir, "constructor", doc.Doc{"state": "todo", "createdAt": 1}), second)
	recorded := must(os.Stat(store.StateFile(taskDir)))
	fixture.Must(t, store.RecordNewSubTasks(taskDir, knownIDs))

	times := map[any][]any{}
	for _, subTask := range subTasks(t, taskDir) {
		times[subTask["id"]] = list(subTask["createdAt"], subTask["updatedAt"])
	}
	ms := func(at time.Time) float64 { return float64(at.UnixMilli()) }
	equal(t, times, map[any][]any{"old": list(nil, ms(first)), "constructor": list(ms(first), ms(second))})
	if !os.SameFile(recorded, must(os.Stat(store.StateFile(taskDir)))) {
		t.Fatal("state.json was written without new sub-tasks")
	}
}

func TestRecoversTasksThatWereRunningWhenTheAppDied(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	must(store.SetState(taskDir, doc.Doc{"status": "running", "replies": list(doc.Doc{"subTaskId": "a", "status": "sent"})}))
	must(store.RecoverInterrupted(home.ProjectsDir))
	state := readState(t, taskDir)
	equal(t, state["status"], "interrupted")
	equal(t, state["stopReason"], "crash")
	equal(t, replyPairs(t, taskDir, "status"), [][]any{{"queued"}})
}

func TestReturnsTasksToResumeStoppedByAppQuitOrCrashNotByTheUser(t *testing.T) {
	home := fixture.NewHome(t)
	quit := create(t, home, store.TaskInput{Description: "quit"})
	crashed := create(t, home, store.TaskInput{Description: "crashed"})
	stoppedByUser := create(t, home, store.TaskInput{Description: "stoppedByUser"})
	legacy := create(t, home, store.TaskInput{Description: "legacy"})
	restarted := create(t, home, store.TaskInput{Description: "restarted"})
	deleting := create(t, home, store.TaskInput{Description: "deleting"})
	must(store.SetState(quit, doc.Doc{"status": "running", "stopReason": "app-quit"}))
	must(store.SetState(crashed, doc.Doc{"status": "running"}))
	must(store.SetState(stoppedByUser, doc.Doc{"status": "interrupted", "stopReason": "user"}))
	must(store.SetState(legacy, doc.Doc{"status": "interrupted"}))
	must(store.SetState(restarted, doc.Doc{"status": "running", "stopReason": "restart", "stoppedSubTasks": list("a")}))
	must(store.SetState(deleting, doc.Doc{"status": "running", "stopReason": "sub-task-deletion"}))
	resumed := must(store.RecoverInterrupted(home.ProjectsDir))
	slices.Sort(resumed)
	expected := []string{quit, crashed, restarted, deleting}
	slices.Sort(expected)
	equal(t, resumed, expected)
	equal(t, readState(t, quit)["stopReason"], "app-quit")
	equal(t, readState(t, restarted)["stoppedSubTasks"], list("a"))
}

func TestAppStartNeitherChangesNorResumesADraft(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{Draft: true})
	draft := readState(t, taskDir)
	equal(t, must(store.RecoverInterrupted(home.ProjectsDir)), []string{})
	equal(t, readState(t, taskDir), draft)
}

func TestCreatesAProjectWithoutTasksAndFindsItsSpec(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := must(store.CreateProject(home.ProjectsDir, home.SourceDir))
	equal(t, must(store.CreateProject(home.ProjectsDir, home.SourceDir+"/")), projectDir)
	project := func() doc.Doc { return listProjects(t, home.ProjectsDir)[0] }
	equal(t, project()["path"], home.SourceDir)
	equal(t, len(store.ProjectTasks(project())), 0)
	equal(t, project()["spec"], nil)
	fixture.WriteFile(t, store.SpecOf(projectDir), `{"title": "Spec", "goal": "Echo"}`)
	equal(t, project()["spec"], store.SpecOf(projectDir))
	_, err := store.CreateProject(home.ProjectsDir, "relative")
	failsWith(t, err, "absolute")
}

func TestRecoversProjectSpecsThatWereRunningWhenTheAppDied(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := must(store.CreateProject(home.ProjectsDir, home.SourceDir))
	must(store.SetState(projectDir, doc.Doc{"specStatus": "running"}))
	must(store.RecoverInterrupted(home.ProjectsDir))
	equal(t, readState(t, projectDir)["specStatus"], "interrupted")
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestDeletesOnlyTheDirectoryOfTheProject(t *testing.T) {
	home := fixture.NewHome(t)
	fixture.WriteFile(t, filepath.Join(home.SourceDir, "main.go"), "package main")
	otherSource := filepath.Join(home.Root, "my-service-other")
	fixture.Must(t, os.MkdirAll(otherSource, 0o755))
	taskDir := create(t, home, store.TaskInput{Attachments: []store.Attachment{pasted("notes.txt", "notes")}})
	fixture.Must(t, os.Symlink(home.SourceDir, filepath.Join(taskDir, "link-to-source")))
	otherDir := must(store.CreateProject(home.ProjectsDir, otherSource))
	projectDir := store.ProjectDirOf(taskDir)
	fixture.Must(t, store.RemoveProject(home.ProjectsDir, projectDir))
	equal(t, exists(projectDir), false)
	equal(t, string(must(os.ReadFile(filepath.Join(home.SourceDir, "main.go")))), "package main")
	equal(t, field(listProjects(t, home.ProjectsDir), "dir"), list(otherDir))
}

func TestDeletesNothingButProjects(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	projectDir := store.ProjectDirOf(taskDir)
	withoutState := filepath.Join(home.ProjectsDir, "not-a-project")
	fixture.Must(t, os.MkdirAll(withoutState, 0o755))
	fixture.WriteFile(t, filepath.Join(home.ProjectsDir, "state.json"), "{}")
	fixture.WriteFile(t, filepath.Join(home.SourceDir, "state.json"), "{}")
	for _, directory := range []string{
		home.ProjectsDir, projectDir + "/..", taskDir, withoutState, home.SourceDir, home.ProjectsDir + "/../my-service", projectDir + "-missing",
	} {
		failsWith(t, store.RemoveProject(home.ProjectsDir, directory), "Not a project directory")
	}
	for _, directory := range []string{taskDir, withoutState, home.SourceDir} {
		equal(t, exists(directory), true)
	}
}

func TestKeepsAProjectWhoseDirectoryContainsTheSourcesOfAnyProject(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	projectDir := store.ProjectDirOf(taskDir)
	worktree := filepath.Join(taskDir, "worktrees", "a")
	fixture.Must(t, os.MkdirAll(worktree, 0o755))
	worktreeProject := must(store.CreateProject(home.ProjectsDir, worktree))
	failsWith(t, store.RemoveProject(home.ProjectsDir, projectDir), "contains the sources")
	equal(t, exists(worktree), true)

	fixture.Must(t, store.RemoveProject(home.ProjectsDir, worktreeProject))
	for _, source := range []string{"", "tasks", "..source"} {
		must(store.SetState(projectDir, doc.Doc{"path": filepath.Join(projectDir, source)}))
		failsWith(t, store.RemoveProject(home.ProjectsDir, projectDir), "contains the sources")
	}
	equal(t, exists(worktree), true)
}

func TestDeletesOnlyTheDirectoryOfTheTask(t *testing.T) {
	home := fixture.NewHome(t)
	fixture.WriteFile(t, filepath.Join(home.SourceDir, "main.go"), "package main")
	taskDir := create(t, home, store.TaskInput{Draft: true, Attachments: []store.Attachment{pasted("notes.txt", "notes")}})
	fixture.Must(t, os.Symlink(home.SourceDir, filepath.Join(taskDir, "link-to-source")))
	siblingDir := create(t, home, store.TaskInput{Description: "Ping service"})
	fixture.Must(t, store.RemoveTask(home.ProjectsDir, taskDir))
	equal(t, exists(taskDir), false)
	equal(t, string(must(os.ReadFile(filepath.Join(home.SourceDir, "main.go")))), "package main")
	project := listProjects(t, home.ProjectsDir)[0]
	equal(t, project["dir"], store.ProjectDirOf(taskDir))
	equal(t, field(store.ProjectTasks(project), "dir"), list(siblingDir))
}

func TestDeletesNothingButTasks(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	projectDir := store.ProjectDirOf(taskDir)
	tasksDir := filepath.Join(projectDir, "tasks")
	worktree := filepath.Join(taskDir, "worktrees", "a")
	withoutState := filepath.Join(tasksDir, "not-a-task")
	outsideTasks := filepath.Join(projectDir, "other", "a")
	withoutProject := filepath.Join(home.ProjectsDir, "not-a-project", "tasks", "a")
	outsideProjects := filepath.Join(home.SourceDir, "tasks", "a")
	directories := []string{worktree, withoutState, outsideTasks, withoutProject, outsideProjects}
	for _, directory := range directories {
		fixture.Must(t, os.MkdirAll(directory, 0o755))
	}
	for _, directory := range []string{home.ProjectsDir, tasksDir, home.SourceDir, worktree, outsideTasks, withoutProject, outsideProjects} {
		fixture.WriteFile(t, filepath.Join(directory, "state.json"), "{}")
	}
	invalid := append(slices.Clone(directories), home.ProjectsDir, projectDir, tasksDir, home.SourceDir, taskDir+"/..",
		home.ProjectsDir+"/../my-service/tasks/a", taskDir+"-missing")
	for _, directory := range invalid {
		failsWith(t, store.RemoveTask(home.ProjectsDir, directory), "Not a task directory")
	}
	for _, directory := range append(directories, taskDir) {
		equal(t, exists(directory), true)
	}
}

func TestKeepsATaskWhoseDirectoryContainsTheSourcesOfAnyProject(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	siblingDir := create(t, home, store.TaskInput{Description: "Ping service"})
	worktree := filepath.Join(taskDir, "worktrees", "a")
	fixture.Must(t, os.MkdirAll(worktree, 0o755))
	worktreeProject := must(store.CreateProject(home.ProjectsDir, worktree))
	failsWith(t, store.RemoveTask(home.ProjectsDir, taskDir), "Cannot delete the task, .* contains the sources")
	equal(t, exists(worktree), true)

	fixture.Must(t, store.RemoveTask(home.ProjectsDir, siblingDir))
	fixture.Must(t, store.RemoveProject(home.ProjectsDir, worktreeProject))
	fixture.Must(t, store.RemoveTask(home.ProjectsDir, taskDir))
	equal(t, exists(taskDir) || exists(siblingDir), false)
}

func subTaskFile(taskDir, id string) string { return filepath.Join(taskDir, "sub-task-"+id+".json") }

func createWorktree(t *testing.T, taskDir, id string) string {
	worktree := filepath.Join(taskDir, "worktrees", id)
	fixture.WriteFile(t, filepath.Join(worktree, "main.go"), "package main")
	return worktree
}

func TestDeletesOnlyTheFileAndTheWorktreeOfTheSubTask(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	fixture.WriteFile(t, filepath.Join(home.SourceDir, "main.go"), "package main")
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress", "worktree": home.SourceDir})
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "todo"})
	worktree, sibling := createWorktree(t, taskDir, "a"), createWorktree(t, taskDir, "b")
	fixture.Must(t, os.Symlink(home.SourceDir, filepath.Join(worktree, "link-to-source")))
	fixture.Must(t, store.RemoveSubTask(home.ProjectsDir, taskDir, "a"))
	equal(t, exists(worktree) || exists(subTaskFile(taskDir, "a")), false)
	equal(t, exists(filepath.Join(sibling, "main.go")) && exists(filepath.Join(home.SourceDir, "main.go")), true)
	equal(t, field(subTasks(t, taskDir), "id"), list("b"))
	equal(t, readState(t, taskDir)["deletedSubTasks"], list("a"))
}

func TestDeletingASubTaskRemovesItsWorkerAndItsExclusions(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress"})
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "todo", "exclusiveWith": list("a", "c")})
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo"})
	must(store.UpdateWorker(taskDir, "a", doc.Doc{"sessionId": "worker-a"}))
	must(store.UpdateWorker(taskDir, "b", doc.Doc{"sessionId": "worker-b"}))
	fixture.WriteFile(t, store.WorkerLogOf(taskDir, "a"), "{}\n")
	fixture.WriteFile(t, store.WorkerLogOf(taskDir, "b"), "{}\n")

	fixture.Must(t, store.RemoveSubTask(home.ProjectsDir, taskDir, "a"))

	equal(t, exists(store.WorkerLogOf(taskDir, "a")), false)
	equal(t, exists(store.WorkerLogOf(taskDir, "b")), true)
	assertJSON(t, readState(t, taskDir)["workers"], `{"b": {"sessionId": "worker-b"}}`)
	assertJSON(t, fixture.ReadJSON(t, subTaskFile(taskDir, "b")), `{"state": "todo", "exclusiveWith": ["c"]}`)
}

func TestDeletedSubTaskIsDroppedFromTheDependenciesOfTheOthersWhichStayAsTheyAreOtherwise(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	dependent := doc.Doc{"title": "B", "state": "clarify", "dependsOn": list("a", "c"), "questions": list("Q1"), "custom": doc.Doc{"kept": true}}
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
	fixture.WriteSubTask(t, taskDir, "b", dependent)
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo", "dependsOn": "a"})
	fixture.WriteSubTask(t, taskDir, "broken", "{")
	must(store.AddReply(taskDir, store.Reply{SubTaskID: "b", Kind: "answer", Text: "Yes"}, nowMs()+1))
	must(store.UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		return doc.Doc{"replies": store.MoveReplies(doc.List(state, "replies"), "queued", "sent")}
	}))
	subTask := func(id string) doc.Doc {
		for _, subTask := range subTasks(t, taskDir) {
			if subTask["id"] == id {
				return subTask
			}
		}
		return nil
	}
	updatedAt := subTask("b")["updatedAt"].(float64)
	fixture.Must(t, store.RemoveSubTask(home.ProjectsDir, taskDir, "a"))
	expected := doc.Copy(dependent)
	expected["dependsOn"] = list("c")
	assertJSON(t, fixture.ReadJSON(t, subTaskFile(taskDir, "b")), string(must(doc.Marshal(expected))))
	assertJSON(t, fixture.ReadJSON(t, subTaskFile(taskDir, "c")), `{"state": "todo", "dependsOn": "a"}`)
	if difference := subTask("b")["updatedAt"].(float64) - updatedAt; difference > 0.01 || difference < -0.01 {
		t.Fatalf("modification time moved by %v", difference)
	}
	equal(t, subTask("b")["replyPending"], true)
}

func TestRepliesAndTheStopOfADeletedSubTaskAreSettledThoseOfTheOthersStay(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	for _, id := range []string{"a", "b"} {
		fixture.WriteSubTask(t, taskDir, id, doc.Doc{"state": "todo"})
		fixture.Must(t, reply(taskDir, id, "start", ""))
	}
	must(store.SetState(taskDir, doc.Doc{"stoppedSubTasks": list("a", "b")}))
	fixture.Must(t, store.RemoveSubTask(home.ProjectsDir, taskDir, "a"))
	equal(t, replyPairs(t, taskDir, "subTaskId", "status"), [][]any{{"a", "handled"}, {"b", "queued"}})
	equal(t, readState(t, taskDir)["stoppedSubTasks"], list("b"))
}

func TestDeletesNeitherTheOnlySubTaskNorUnknownOnes(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
	failsWith(t, store.RemoveSubTask(home.ProjectsDir, taskDir, "a"), "only sub-task .* delete the task instead")
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "todo"})
	fixture.WriteSubTask(t, taskDir, "..", doc.Doc{"state": "todo"})
	fixture.WriteSubTask(t, taskDir, ".", doc.Doc{"state": "todo"})
	createWorktree(t, taskDir, "c")
	for _, id := range []string{"c", "", ".", "..", "../worktrees/c"} {
		failsWith(t, store.RemoveSubTask(home.ProjectsDir, taskDir, id), "Unknown sub-task")
	}
	failsWith(t, store.RemoveSubTask(home.ProjectsDir, store.ProjectDirOf(taskDir), "a"), "Not a task directory")
	failsWith(t, store.RemoveSubTask(home.ProjectsDir, home.SourceDir, "a"), "Not a task directory")
	equal(t, exists(filepath.Join(taskDir, "worktrees", "c")), true)
	equal(t, field(subTasks(t, taskDir), "id"), list("a", "b"))
	equal(t, readState(t, taskDir)["deletedSubTasks"], nil)
}

func TestKeepsASubTaskWhoseWorktreeContainsTheSourcesOfAnyProject(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	for _, id := range []string{"a", "b"} {
		fixture.WriteSubTask(t, taskDir, id, doc.Doc{"state": "todo"})
	}
	worktree := createWorktree(t, taskDir, "a")
	must(store.CreateProject(home.ProjectsDir, worktree))
	failsWith(t, store.RemoveSubTask(home.ProjectsDir, taskDir, "a"), "Cannot delete the sub-task, .* contains the sources")
	equal(t, exists(worktree) && exists(subTaskFile(taskDir, "a")), true)
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo"})
	fixture.Must(t, store.RemoveSubTask(home.ProjectsDir, taskDir, "b"))
	equal(t, exists(subTaskFile(taskDir, "b")), false)
}

func TestEveryNewTaskGetsTheCurrentProjectSpecAttachedFirst(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := must(store.CreateProject(home.ProjectsDir, home.SourceDir))
	equal(t, readState(t, create(t, home, store.TaskInput{Description: "Before"}))["attachments"], list())
	fixture.WriteFile(t, store.SpecOf(projectDir), `{"title": "my-service"}`)
	notes := writeSource(t, home, "notes.txt", "notes")
	taskDir := create(t, home, store.TaskInput{Draft: true, Attachments: []store.Attachment{notes}})
	equal(t, readState(t, taskDir)["attachments"], list("project-spec.json", "notes.txt"))
	equal(t, string(must(os.ReadFile(must(store.AttachmentPath(taskDir, "project-spec.json"))))), `{"title": "my-service"}`)
}

func TestTaskSnapshotsKeepProjectDecisionsWithoutInheritingQuestionsOrDefaults(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := must(store.CreateProject(home.ProjectsDir, home.SourceDir))
	spec := `{"goal": "Send reports", "questions": [{"id": "Q1", "status": "open"}, {"id": "Q2", "status": "assumed"},
		{"id": "Q3", "status": "answered"}, {"id": "Q4", "status": "obsolete"}]}`
	fixture.WriteFile(t, store.SpecOf(projectDir), spec)
	copied := must(store.AttachmentPath(create(t, home, store.TaskInput{}), "project-spec.json"))
	assertJSON(t, fixture.ReadJSON(t, copied), `{"goal": "Send reports", "questions": [{"id": "Q3", "status": "answered"}, {"id": "Q4", "status": "obsolete"}]}`)
	equal(t, string(must(os.ReadFile(store.SpecOf(projectDir)))), spec)
}

func TestLegacyTaskSnapshotsOmitUnclearThroughTheNextSectionOrEndOfFile(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := must(store.CreateProject(home.ProjectsDir, home.SourceDir))
	for _, tail := range []string{"", "## Decisions\n- Q2: Daily"} {
		fixture.WriteFile(t, filepath.Join(projectDir, "spec.md"), "# Reports\n## Unclear\n### Blocking\n- Q1. When?\n"+tail)
		description := tail
		if description == "" {
			description = "First task"
		}
		taskDir := create(t, home, store.TaskInput{Description: description})
		equal(t, string(must(os.ReadFile(must(store.AttachmentPath(taskDir, "project-spec.md"))))), "# Reports\n"+tail)
	}
}

func TestFoldedTasksAreRecordedOnce(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := must(store.CreateProject(home.ProjectsDir, home.SourceDir))
	must(store.RecordFoldedTasks(projectDir, []string{"first"}))
	must(store.RecordFoldedTasks(projectDir, []string{"first", "second"}))
	equal(t, readState(t, projectDir)["specTasks"], list("first", "second"))
}

func TestAPullRequestNeedsAFeatureBranch(t *testing.T) {
	home := fixture.NewHome(t)
	for _, featureBranch := range []bool{true, false} {
		taskDir := create(t, home, store.TaskInput{Description: fmt.Sprint("Feature branch ", featureBranch), FeatureBranch: featureBranch, CreatePullRequest: true})
		equal(t, readTask(t, taskDir)["createPullRequest"], featureBranch)
	}
}

func TestTheTaskOfANewProjectTakesThePullRequestSetting(t *testing.T) {
	home := fixture.NewHome(t)
	fixture.Must(t, store.UpdateSettings(home.Root, doc.Doc{"featureBranch": true, "createPullRequest": true}))
	projectDir := writeNewProject(t, home, doc.Doc{"description": "Implement my-service"})
	taskDir := must(store.CreateNewProjectTask(home.ProjectsDir, projectDir, time.Now()))
	equal(t, readTask(t, taskDir)["createPullRequest"], true)
}

func TestDraftsKeepTheReviewAndFeatureBranchOptions(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{Draft: true, RequireReview: true, FeatureBranch: true})
	must(store.ImplementDraft(taskDir))
	task := readTask(t, taskDir)
	equal(t, task["requireReview"], true)
	equal(t, task["featureBranch"], true)
}

func TestSubTasksThatCanNeverStartAreProblemsOfTheTask(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := create(t, home, store.TaskInput{})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo", "dependsOn": list("gone")})
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "todo", "dependsOn": list("c")})
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo", "dependsOn": list("b")})
	fixture.WriteSubTask(t, taskDir, "d", doc.Doc{"state": "done", "dependsOn": list("gone"), "exclusiveWith": list("gone")})
	task := must(store.ReadTask(taskDir))
	equal(t, store.TaskProblems(task), []string{
		"Sub-task a depends on gone, which does not exist.",
		"Sub-task b depends on itself through its dependencies.",
		"Sub-task c depends on itself through its dependencies.",
	})
}

func TestTheCoreAddsASubTaskAfterTheOthersOnceAndNeverADeletedOne(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "done", "priority": 3})
	fixture.Must(t, store.AddSubTask(taskDir, "fix", doc.Doc{"title": "Fix", "description": "First"}))
	fixture.Must(t, store.AddSubTask(taskDir, "fix", doc.Doc{"title": "Fix", "description": "Second"}))
	added := subTasks(t, taskDir)[1]
	equal(t, []any{added["id"], added["state"], added["priority"], added["description"]}, []any{"fix", "todo", float64(4), "First"})
	equal(t, added["dependsOn"], []any{})
	equal(t, added["createdAt"] != nil, true)

	fixture.UpdateState(t, taskDir, doc.Doc{"deletedSubTasks": []any{"gone"}})
	fixture.Must(t, store.AddSubTask(taskDir, "gone", doc.Doc{"title": "Gone"}))
	equal(t, len(subTasks(t, taskDir)), 2)
}

func TestReviewRoundsAreAddedAndUpdatedByTheirNumber(t *testing.T) {
	taskDir := create(t, fixture.NewHome(t), store.TaskInput{})
	must(store.UpdateReview(taskDir, 1, doc.Doc{"status": store.ReviewRunning, "tip": "a"}))
	must(store.UpdateReview(taskDir, 1, doc.Doc{"status": store.ReviewFinished}))
	must(store.UpdateReview(taskDir, 2, doc.Doc{"status": store.ReviewStopped}))
	reviews := store.Reviews(readState(t, taskDir))
	equal(t, reviews, []doc.Doc{{"round": float64(1), "status": "finished", "tip": "a"}, {"round": float64(2), "status": "stopped"}})
	equal(t, []bool{store.IsReviewOver(reviews[0]), store.IsReviewOver(reviews[1])}, []bool{true, false})
}
