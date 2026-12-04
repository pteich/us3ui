package ui

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/pteich/us3ui/storage"
)

// fakeStore answers StatObject from stats; hold keeps the answer of a key
// back until its channel closes. The metadata pane needs nothing else of a
// connection.
type fakeStore struct {
	stats map[string]storage.ObjectInfo
	hold  map[string]chan struct{}
	calls chan statCall
}

type statCall struct {
	key string
	ctx context.Context
}

func (s *fakeStore) StatObject(ctx context.Context, key string) (storage.ObjectInfo, error) {
	if s.calls != nil {
		s.calls <- statCall{key: key, ctx: ctx}
	}
	if hold, ok := s.hold[key]; ok {
		<-hold // simulate a backend that takes time to return after cancellation
	}
	info, ok := s.stats[key]
	if !ok {
		return storage.ObjectInfo{}, errors.New("no such object: " + key)
	}
	return info, nil
}

func (*fakeStore) ListObjectsBatch(context.Context, string, string, int) ([]storage.ObjectInfo, error) {
	return nil, errors.New("not needed here")
}

func (*fakeStore) UploadObjectReader(context.Context, string, io.Reader, int64, string) error {
	return errors.New("not needed here")
}

func (*fakeStore) DownloadObject(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("not needed here")
}

func (*fakeStore) DeleteObject(context.Context, string) error {
	return errors.New("not needed here")
}

// capturePosts takes what goroutines post to the main thread for the test to
// run itself: without a window there is none.
func capturePosts(a *app) chan func() {
	posts := make(chan func(), 10)
	a.post = func(fn func()) { posts <- fn }
	return posts
}

// settle runs the one callback a goroutine posted, as the window would.
func settle(t *testing.T, posts chan func()) {
	t.Helper()
	select {
	case fn := <-posts:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("nothing was posted")
	}
}

func click(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	if err := tt.Click(s); err != nil {
		t.Fatal(err)
	}
}

func TestMetadataPaneFollowsSelection(t *testing.T) {
	a := testApp(t)
	posts := capturePosts(a)
	a.svc = &fakeStore{stats: map[string]storage.ObjectInfo{
		"README.md": {
			Key:          "README.md",
			Size:         1500,
			LastModified: a.files.all[3].LastModified,
			ContentType:  "text/markdown",
			Metadata:     []storage.Field{{Name: "Permissions", Value: "-rw-r--r-- (0644)"}},
		},
	}}
	tt := ui.NewTester(a.view, 1000, 600)
	click(t, tt, "README.md")
	if tt.HasText("METADATA") || len(posts) != 0 {
		t.Fatalf("closed pane shown or stat requested: %q", tt.Texts())
	}

	click(t, tt, "Metadata")
	if !tt.HasText("1.5 kB (1500 bytes)") { // the listing's data shows before the connection answers
		t.Fatalf("listing data missing right after opening: %q", tt.Texts())
	}
	settle(t, posts)
	tt.Frame()
	for _, want := range []string{"Content Type", "text/markdown", "Permissions", "-rw-r--r-- (0644)"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q: %q", want, tt.Texts())
		}
	}

	// A failing stat keeps the listing's data and says why.
	click(t, tt, "logs/app.log")
	settle(t, posts)
	tt.Frame()
	if !tt.HasText("Could not read all metadata: no such object: logs/app.log") || !tt.HasText("1.5 kB (1500 bytes)") {
		t.Errorf("stat failure not shown with the listing's data: %q", tt.Texts())
	}

	// Several selected objects are summarized.
	if err := tt.ClickWith(ui.Cmd, "data/report.csv"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("2 objects selected · 3.0 kB total") {
		t.Errorf("selection not summarized: %q", tt.Texts())
	}

	click(t, tt, "README.md")
	settle(t, posts)
	tt.Frame()
	click(t, tt, "Copy All")
	mod := a.files.all[3].LastModified.Local().Format("2006-01-02 15:04:05")
	want := "Name: README.md\nSize: 1.5 kB (1500 bytes)\nLast Modified: " + mod +
		"\nContent Type: text/markdown\nPermissions: -rw-r--r-- (0644)\n"
	if got := tt.Clipboard(); got != want {
		t.Errorf("copied %q, want %q", got, want)
	}

	click(t, tt, "Metadata") // the toolbar toggle closes the pane again
	if tt.HasText("METADATA") || a.files.details.key != "" {
		t.Errorf("toolbar toggle did not close the pane: %q", tt.Texts())
	}
}

func TestMetadataPaneDropsSupersededAnswer(t *testing.T) {
	a := testApp(t)
	posts := capturePosts(a)
	hold := make(chan struct{})
	a.svc = &fakeStore{
		hold: map[string]chan struct{}{"README.md": hold},
		stats: map[string]storage.ObjectInfo{
			"README.md":       {Key: "README.md", Metadata: []storage.Field{{Name: "Note", Value: "readme"}}},
			"data/report.csv": {Key: "data/report.csv", Metadata: []storage.Field{{Name: "Note", Value: "report"}}},
		},
	}
	tt := ui.NewTester(a.view, 1000, 600)
	click(t, tt, "Metadata")
	click(t, tt, "README.md")       // its answer is held back
	click(t, tt, "data/report.csv") // and superseded before it comes
	close(hold)                     // the readme's stat returns after the selection changed
	settle(t, posts)                // the obsolete answer is discarded and starts the next stat
	tt.Frame()
	if tt.HasText("readme") {
		t.Fatalf("superseded metadata was displayed: %q", tt.Texts())
	}
	settle(t, posts) // the report's answer
	tt.Frame()
	if !tt.HasText("report") || tt.HasText("readme") {
		t.Errorf("stale answer not dropped: %q", tt.Texts())
	}
}

func TestMetadataPaneOpensAndCloses(t *testing.T) {
	a := testApp(t)
	posts := capturePosts(a)
	hold := make(chan struct{})
	a.svc = &fakeStore{
		hold:  map[string]chan struct{}{"README.md": hold},
		stats: map[string]storage.ObjectInfo{"README.md": {Key: "README.md", Metadata: []storage.Field{{Name: "Note", Value: "readme"}}}},
	}
	d := &a.files.details
	tt := ui.NewTester(a.view, 1000, 600)
	click(t, tt, "README.md")
	tt.Key(ui.Cmd, ui.KeyI)
	if !tt.HasText("METADATA") || d.key != "README.md" {
		t.Fatalf("Cmd+I did not open the pane on the selected object: %q", tt.Texts())
	}

	click(t, tt, "Hide")
	if tt.HasText("METADATA") || d.key != "" || d.loading {
		t.Fatalf("closed pane still shown or its request not abandoned: %q", tt.Texts())
	}
	close(hold)
	settle(t, posts)
	tt.Frame()
	if tt.HasText("METADATA") || d.cancel != nil {
		t.Errorf("late answer reopened the pane or left the request active: %q", tt.Texts())
	}

	// The row's context menu opens it too.
	if err := tt.RightClick("README.md"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Metadata"); err != nil {
		t.Fatal(err)
	}
	settle(t, posts)
	tt.Frame()
	if !tt.HasText("readme") {
		t.Errorf("context menu did not open the pane: %q", tt.Texts())
	}
}

func TestMetadataPaneKeepsKeyboardFocus(t *testing.T) {
	a := testApp(t)
	posts := capturePosts(a)
	a.svc = &fakeStore{stats: map[string]storage.ObjectInfo{
		"logs/app.log":   {Key: "logs/app.log"},
		"logs/old/a.log": {Key: "logs/old/a.log"},
	}}
	tt := ui.NewTester(a.view, 1000, 600)
	click(t, tt, "logs/app.log")
	tt.Key(ui.Cmd, ui.KeyI)
	settle(t, posts)
	tt.Frame()
	if !tt.HasText("METADATA") {
		t.Fatal("Cmd+I did not open the pane")
	}

	tt.Key(0, ui.KeyDown)
	if !a.files.sel.Has("logs/old/a.log") || a.files.details.key != "logs/old/a.log" {
		t.Errorf("Down left the metadata on %q, want logs/old/a.log", a.files.details.key)
	} else {
		settle(t, posts)
		tt.Frame()
	}
	tt.Key(ui.Cmd, ui.KeyI)
	if tt.HasText("METADATA") {
		t.Error("the second Cmd+I did not close the pane")
	}
}

func TestMetadataPaneCoalescesPendingSelections(t *testing.T) {
	a := testApp(t)
	posts := capturePosts(a)
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	calls := make(chan statCall, 3)
	a.svc = &fakeStore{
		calls: calls,
		hold:  map[string]chan struct{}{"README.md": hold},
		stats: map[string]storage.ObjectInfo{
			"README.md":    {Key: "README.md"},
			"logs/app.log": {Key: "logs/app.log", Metadata: []storage.Field{{Name: "Note", Value: "latest"}}},
		},
	}
	waitForCall := func(want string) context.Context {
		t.Helper()
		select {
		case call := <-calls:
			if call.key != want {
				t.Fatalf("stat requested for %q, want %q", call.key, want)
			}
			return call.ctx
		case <-time.After(2 * time.Second):
			t.Fatalf("stat for %q was never requested", want)
			return nil
		}
	}
	tt := ui.NewTester(a.view, 1000, 600)
	click(t, tt, "Metadata")
	click(t, tt, "README.md")
	ctx := waitForCall("README.md")
	if _, ok := ctx.Deadline(); !ok {
		t.Error("stat request has no deadline")
	}
	click(t, tt, "data/report.csv")
	click(t, tt, "logs/app.log")
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Errorf("superseded request context error = %v, want canceled", ctx.Err())
	}
	select {
	case call := <-calls:
		t.Fatalf("stat for %q started while the first call was still blocked", call.key)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	settle(t, posts)
	waitForCall("logs/app.log")
	settle(t, posts)
	tt.Frame()
	if !tt.HasText("latest") {
		t.Errorf("missing latest metadata: %q", tt.Texts())
	}
}

func TestMetadataPaneUsesCompleteListingMetadata(t *testing.T) {
	a := testApp(t)
	capturePosts(a)
	for i := range a.files.all {
		if a.files.all[i].Key == "README.md" {
			a.files.all[i].Metadata = []storage.Field{{Name: "Path", Value: "/files/README.md"}}
		}
	}
	a.svc = &fakeStore{}
	tt := ui.NewTester(a.view, 1000, 600)
	click(t, tt, "Metadata")
	click(t, tt, "README.md")
	if !tt.HasText("/files/README.md") || a.files.details.loading {
		t.Errorf("the complete listing should display immediately without a stat: %q", tt.Texts())
	}
}
