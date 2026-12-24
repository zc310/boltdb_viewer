package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"boltdb_viewer/internal/store"

	"github.com/egoist/mygo/ui"
	bolt "go.etcd.io/bbolt"
)

func TestBrowseSample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.db")
	if err := store.CreateSample(path); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b, err := newBrowser(db)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(b.view, 1000, 700)
	if !tester.HasText("Users") {
		t.Fatal("root bucket missing")
	}
	if err := tester.Click("Users"); err != nil {
		t.Fatal(err)
	}
	if b.selected == nil || !b.selected.entry.IsBucket {
		t.Fatal("selecting a bucket did not show its details")
	}
	var users *node
	for _, root := range b.roots {
		if string(root.entry.Name) == "Users" {
			users = root
		}
	}
	if users == nil {
		t.Fatal("Users bucket missing")
	}
	b.load(users)
	if !users.loaded || len(users.children) == 0 {
		t.Fatal("bucket did not load")
	}
	b.toggleNode(users)
	if len(b.rows) <= len(b.roots) {
		t.Fatal("expanded children missing from tree rows")
	}
	b.toggleNode(users)
	if len(b.rows) != len(b.roots) {
		t.Fatal("collapsed children remain in tree rows")
	}
	for _, child := range users.children {
		if string(child.entry.Name) == "user:1" {
			b.selectNode(child)
			if !strings.Contains(b.value, `"name": "User 1"`) {
				t.Fatalf("unexpected value: %q", b.value)
			}
			return
		}
	}
	t.Fatal("user:1 missing")
}

func TestLargeValuePreviewAndExport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.db")
	raw := bytes.Repeat([]byte("abcd"), 1<<20)
	db, err := bolt.Open(path, 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		bucket, err := tx.CreateBucket([]byte("bucket"))
		if err != nil {
			return err
		}
		return bucket.Put([]byte("key"), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	b, err := newBrowser(st)
	if err != nil {
		t.Fatal(err)
	}
	b.load(b.roots[0])
	b.selectNode(b.roots[0].children[0])
	if len(b.data) != previewLimit || !strings.Contains(b.status, "showing first 4096 bytes") {
		t.Fatalf("preview length %d, status %q", len(b.data), b.status)
	}
	b.mode = "Hex"
	b.renderValue()
	if len(b.value) > previewLimit*6 {
		t.Fatalf("hex preview unexpectedly large: %d bytes", len(b.value))
	}
	var exported bytes.Buffer
	if err := st.WriteValue(store.NewPath("bucket"), []byte("key"), &exported); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(exported.Bytes(), raw) {
		t.Fatal("export does not contain the full value")
	}
}

func TestTreeOnlyBuildsVisibleRows(t *testing.T) {
	b := &browser{width: 300, mode: "Base64"}
	for i := range 2000 {
		b.roots = append(b.roots, &node{entry: store.Node{Name: []byte(fmt.Sprintf("bucket-%04d", i))}})
	}
	b.rebuildRows()
	tester := ui.NewTester(b.view, 1000, 700)
	if !tester.HasText("bucket-0000") {
		t.Fatal("first tree row missing")
	}
	if tester.HasText("bucket-1999") {
		t.Fatal("offscreen tree rows should not be built")
	}
}

func TestTreeExpandAndAboutDialog(t *testing.T) {
	b := &browser{width: 300, mode: "Base64"}
	parent := &node{entry: store.Node{Name: []byte("parent"), IsBucket: true, HasKids: true}, loaded: true}
	parent.children = []*node{{entry: store.Node{Name: []byte("child")}, parent: store.NewPath("parent")}}
	b.roots = []*node{parent}
	b.rebuildRows()
	tester := ui.NewTester(b.view, 1000, 700)
	if err := tester.Click("Expand parent"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("child") {
		t.Fatal("expanded child missing")
	}
	if err := tester.Click("child"); err != nil {
		t.Fatal(err)
	}
	if !sameTreeNode(b.selected, parent.children[0]) {
		t.Fatal("selected tree row missing")
	}
	if err := tester.Click("Collapse parent"); err != nil {
		t.Fatal(err)
	}
	if tester.HasText("child") {
		t.Fatal("collapsed child remains visible")
	}
	if err := tester.Click("About"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("BoltDB Viewer") {
		t.Fatal("about dialog missing")
	}
	if err := tester.Click("github.com/zc310/boltdb_viewer"); err != nil {
		t.Fatal(err)
	}
	urls := tester.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://github.com/zc310/boltdb_viewer" {
		t.Fatalf("opened URLs: %v", urls)
	}
	if err := tester.Click("Close"); err != nil {
		t.Fatal(err)
	}
	if b.about {
		t.Fatal("about dialog did not close")
	}
}

func TestAllKeysRowSelection(t *testing.T) {
	entry := store.Entry{Bucket: store.NewPath("Users", "Profile"), Key: []byte("display_name"), Size: 42}
	b := &browser{width: 300, mode: "Base64", table: true, entries: []store.Entry{entry}, total: 1}
	tester := ui.NewTester(b.view, 390, 844)
	if !tester.HasText("display_name") || !tester.HasText("Users/Profile") || !tester.HasText("42 B") {
		t.Fatal("key, bucket or size is missing from the row")
	}
	if err := tester.Click(entry.Label()); err != nil {
		t.Fatal(err)
	}
	if b.table || b.selected == nil || !bytes.Equal(b.selected.entry.Name, entry.Key) || b.selected.parent.String() != entry.Bucket.String() {
		t.Fatal("selecting a row did not open the correct key")
	}
}

func TestValueModesAndNarrowLayout(t *testing.T) {
	b := &browser{width: 300, mode: "Base64", data: []byte("hello")}
	b.renderValue()
	if b.value != "aGVsbG8=" {
		t.Fatalf("base64: %q", b.value)
	}
	b.mode = "Raw"
	b.renderValue()
	if b.value != "hello" {
		t.Fatalf("raw: %q", b.value)
	}
	b.mode = "Hex"
	b.renderValue()
	if !strings.Contains(b.value, "68 65 6c 6c 6f") {
		t.Fatalf("hex: %q", b.value)
	}
	b.mode = "JSON"
	b.data = []byte(`{"b":2,"a":1}`)
	b.pretty = true
	b.renderValue()
	if b.value != "{\n  \"b\": 2,\n  \"a\": 1\n}" {
		t.Fatalf("json pretty: %q", b.value)
	}
	b.pretty = false
	b.renderValue()
	if b.value != `{"b":2,"a":1}` {
		t.Fatalf("json raw: %q", b.value)
	}
	b.data = []byte(`{not json}`)
	b.pretty = true
	b.renderValue()
	if b.value != `{not json}` {
		t.Fatalf("invalid json: %q", b.value)
	}
	b.mode = "Auto"
	b.data = []byte(`{"b":2,"a":1}`)
	b.pretty = true
	b.renderValue()
	if b.effectiveMode() != "JSON" || b.value != "{\n  \"b\": 2,\n  \"a\": 1\n}" {
		t.Fatalf("auto json: %q (%q)", b.value, b.effectiveMode())
	}
	b.data = []byte("123")
	b.renderValue()
	if b.effectiveMode() == "JSON" {
		t.Fatal("JSON scalar detected as JSON in Auto mode")
	}
	b.data = []byte("plain text")
	b.renderValue()
	if b.effectiveMode() == "JSON" {
		t.Fatal("plain text detected as JSON in Auto mode")
	}
	b.data = []byte(`{"truncated":`)
	b.renderValue()
	if b.effectiveMode() != "JSON" {
		t.Fatal("truncated JSON not detected in Auto mode")
	}
	// Auto detects JSON again so the tester renders the code editor.
	b.data = []byte(`{"a":1}`)
	b.pretty = true
	b.renderValue()
	tester := ui.NewTester(b.view, 390, 844)
	if !tester.HasText("Open") {
		t.Fatal("toolbar missing in narrow layout")
	}
	b.detail = true
	tester.Frame()
	if !tester.HasText("Back") {
		t.Fatal("back navigation missing in narrow layout")
	}
	if b.code == nil {
		t.Fatal("JSON code editor missing")
	}
	if got := b.code.Buffer.String(); got != b.value {
		t.Fatalf("JSON editor shows %q, want %q", got, b.value)
	}
	// About sits in the toolbar, which collapses into an overflow menu on
	// narrow screens.
	if err := tester.Click("More"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("About"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("BoltDB Viewer") {
		t.Fatal("about dialog missing in narrow layout")
	}
}

func TestToolbarOverflowsOnNarrowScreens(t *testing.T) {
	b := &browser{width: 300, mode: "Base64"}
	tester := ui.NewTester(b.view, 390, 844)
	if !tester.HasText("Open") {
		t.Fatal("toolbar is missing")
	}
	if err := tester.Click("More"); err != nil {
		t.Fatal(err)
	}
	if menu := tester.Menu(); !slices.Contains(menu, "Export database") {
		t.Fatalf("overflow menu is %q", menu)
	}
}
