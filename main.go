// Command boltdb_viewer browses bbolt databases with MyGo.
package main

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"boltdb_viewer/internal/store"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type node struct {
	entry    store.Node
	parent   store.Path
	open     bool
	loaded   bool
	loading  bool
	children []*node
}

const (
	previewLimit = 4096
	// imageLimit caps how much of an image value is read for a preview.
	imageLimit = 32 << 20
	// imageSide caps the longest side of a decoded image preview.
	imageSide = 2048
)

//go:embed resources/icon.png
var appIconPNG []byte

//go:embed resources/icons/*.svg
var iconFiles embed.FS

var (
	appIcon, _  = ui.DecodeBitmap(appIconPNG)
	treeChevron = loadIcon("chevron")
	treeFolder  = loadIcon("folder")
	treeKey     = loadIcon("key")
	iconOpen    = loadIcon("open")
	iconSample  = loadIcon("sample")
	iconList    = loadIcon("list")
	iconExport  = loadIcon("export")
	iconInfo    = loadIcon("info")
	iconSearch  = loadIcon("search")
	iconDelete  = loadIcon("delete")
)

func loadIcon(name string) *ui.SVG {
	data, err := iconFiles.ReadFile("resources/icons/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return ui.MustParseSVG(data)
}

func labeledIconButton(label string, icon *ui.SVG) ui.Element {
	return ui.Button("").Label(label).Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.NoShrink(true))
		ui.Text(label).Style(s.SingleLine(true))
	})
}

type treeRow struct {
	node  *node
	depth int
}

type browser struct {
	db            *store.Store
	window        *mygo.Window
	roots         []*node
	rows          []treeRow
	value         *ui.Signal[string]
	data          []byte
	mode          *ui.Signal[string]
	pretty        *ui.Signal[bool]
	epoch         uint64
	selection     uint64
	query         *ui.Signal[string]
	hits          []store.Hit
	searching     bool
	results       *ui.Signal[bool]
	detail        bool
	selected      *node
	confirm       *ui.Signal[bool]
	about         *ui.Signal[bool]
	entries       []store.Entry
	page          int
	total         int
	hasMore       bool
	table         *ui.Signal[bool]
	tableBusy     bool
	status        string
	width         *ui.Signal[float32]
	writable      *ui.Signal[bool]
	revision      *ui.Signal[int]
	code          *editor.State
	treeScroll    *ui.ScrollState
	hitsScroll    *ui.ScrollState
	entriesScroll *ui.ScrollState
	image         *ui.Bitmap
	imageType     string
	imageErr      string
}

func newBrowser(db *store.Store) (*browser, error) {
	roots, err := db.Roots()
	if err != nil {
		return nil, err
	}
	b := &browser{
		db:            db,
		width:         ui.NewSignal[float32](300),
		status:        db.Path(),
		mode:          ui.NewSignal("Auto"),
		pretty:        ui.NewSignal(true),
		query:         ui.NewSignal(""),
		value:         ui.NewSignal(""),
		writable:      ui.NewSignal(db.Writable()),
		about:         ui.NewSignal(false),
		results:       ui.NewSignal(false),
		table:         ui.NewSignal(false),
		confirm:       ui.NewSignal(false),
		revision:      ui.NewSignal(0),
		treeScroll:    ui.NewScrollState(),
		hitsScroll:    ui.NewScrollState(),
		entriesScroll: ui.NewScrollState(),
	}
	for _, root := range roots {
		b.roots = append(b.roots, &node{entry: root})
	}
	b.rebuildRows()
	return b, nil
}

// touch asks the view to rebuild: 1.0 views run once, so plain fields the
// view reads change only when a revision signal tells it to run again.
func (b *browser) touch() {
	b.revision.Update(func(n int) int { return n + 1 })
}

// post transfers worker results to the UI thread, discarding results from an
// earlier database after the user opens a different file.
func (b *browser) post(epoch uint64, fn func()) {
	b.window.Update(func() {
		if epoch != b.epoch {
			return
		}
		fn()
		b.touch()
	})
}

func (b *browser) openDialog() {
	win := b.window
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "Open BoltDB file"})
		win.Update(func() {
			if err != nil {
				b.status = err.Error()
				b.touch()
				return
			}
			if len(paths) > 0 {
				b.openPath(paths[0])
			}
		})
	}()
}

func (b *browser) openPath(path string) { b.openPathMode(path, false) }

func (b *browser) openPathMode(path string, writable bool) {
	b.epoch++
	epoch := b.epoch
	old := b.db
	b.db = nil
	b.roots = nil
	b.rows = nil
	b.value.Set("")
	b.data = nil
	b.selected = nil
	b.hits = nil
	b.results.Set(false)
	b.detail = false
	b.searching = false
	b.table.Set(false)
	b.tableBusy = false
	b.status = "Opening " + path
	b.touch()
	go func() {
		if old != nil {
			_ = old.Close()
		}
		db, err := store.Open(path, writable)
		var roots []store.Node
		if err == nil {
			roots, err = db.Roots()
		}
		b.window.Update(func() {
			if epoch != b.epoch || err != nil {
				if db != nil {
					_ = db.Close()
				}
				if epoch == b.epoch && err != nil {
					b.status = err.Error()
					b.touch()
				}
				return
			}
			b.db = db
			b.writable.Set(writable)
			for _, root := range roots {
				b.roots = append(b.roots, &node{entry: root})
			}
			b.rebuildRows()
			b.status = path
			if writable {
				b.status += " — edits enabled; on mobile export the database to save a copy"
			}
			b.touch()
		})
	}()
}

func (b *browser) load(n *node) {
	if n.loaded || n.loading || b.db == nil {
		return
	}
	path := n.parent.Child(n.entry.Name)
	if b.window == nil {
		children, truncated, err := b.db.Children(path, store.DefaultChildLimit)
		b.applyChildren(n, path, children, truncated, err)
		return
	}
	n.loading = true
	db, epoch := b.db, b.epoch
	go func() {
		children, truncated, err := db.Children(path, store.DefaultChildLimit)
		b.post(epoch, func() { b.applyChildren(n, path, children, truncated, err) })
	}()
}

func (b *browser) applyChildren(n *node, path store.Path, children []store.Node, truncated bool, err error) {
	n.loading = false
	if err != nil {
		b.status = err.Error()
		return
	}
	n.loaded = true
	for _, child := range children {
		n.children = append(n.children, &node{entry: child, parent: path})
	}
	b.rebuildRows()
	if truncated {
		b.status = "Bucket listing truncated"
	}
	b.touch()
}

func (b *browser) selectNode(n *node) {
	b.selection++
	selection := b.selection
	b.detail = true
	b.selected = n
	b.data = nil
	b.image = nil
	b.imageType = ""
	b.imageErr = ""
	b.value.Set("")
	b.touch()
	if n.entry.IsBucket {
		b.data = nil
		b.value.Set("Bucket: " + n.parent.Child(n.entry.Name).String())
		b.touch()
		return
	}
	if b.db == nil {
		return
	}
	if b.window == nil {
		value, truncated, err := b.db.Value(n.parent, n.entry.Name, previewLimit)
		if err == nil {
			b.image, b.imageType, b.imageErr = decodeImage(b.db, n.parent, n.entry.Name, value, truncated)
		}
		b.applyValue(n, value, truncated, err)
		return
	}
	db, epoch := b.db, b.epoch
	go func() {
		value, truncated, err := db.Value(n.parent, n.entry.Name, previewLimit)
		var img *ui.Bitmap
		var kind, imgErr string
		if err == nil {
			img, kind, imgErr = decodeImage(db, n.parent, n.entry.Name, value, truncated)
		}
		b.post(epoch, func() {
			if selection == b.selection {
				b.image, b.imageType, b.imageErr = img, kind, imgErr
				b.applyValue(n, value, truncated, err)
			}
		})
	}()
}

// decodeImage decodes a thumbnail of value when it is a PNG, JPEG or GIF,
// reading the whole value when the preview cut it short.
func decodeImage(db *store.Store, parent store.Path, key, value []byte, truncated bool) (*ui.Bitmap, string, string) {
	kind := imageKind(value)
	if kind == "" {
		return nil, "", ""
	}
	data := value
	if truncated {
		full, tooLarge, err := db.Value(parent, key, imageLimit)
		if err != nil {
			return nil, kind, err.Error()
		}
		if tooLarge {
			return nil, kind, "image is too large to preview"
		}
		data = full
	}
	img, err := ui.DecodeBitmapScaled(data, imageSide)
	if err != nil {
		return nil, kind, err.Error()
	}
	return img, kind, ""
}

// imageKind reports the format of data when it is a PNG, JPEG or GIF.
func imageKind(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "JPEG"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "GIF"
	}
	return ""
}

// copyText puts s on the clipboard and reports what was copied.
func (b *browser) copyText(what, s string) {
	if s == "" {
		return
	}
	ui.Current().Clipboard().SetText(s)
	b.status = "Copied " + what
	b.touch()
}

func (b *browser) copyKey(n *node) {
	if n == nil {
		return
	}
	b.copyText("key", string(n.entry.Name))
}

func (b *browser) copyPath(n *node) {
	if n == nil || len(n.entry.Name) == 0 {
		return
	}
	b.copyText("path", n.parent.Child(n.entry.Name).String())
}

func (b *browser) copyValue() {
	b.copyText("value", b.value.Get())
}

func (b *browser) changeWritable(on bool) {
	if b.db == nil {
		return
	}
	b.openPathMode(b.db.Path(), on)
}

func (b *browser) deleteSelected() {
	if b.db == nil || !b.db.Writable() || b.selected == nil {
		return
	}
	db, n, epoch := b.db, b.selected, b.epoch
	go func() {
		var err error
		if n.entry.IsBucket {
			err = db.DeleteBucket(n.parent.Child(n.entry.Name))
		} else {
			err = db.DeleteKey(n.parent, n.entry.Name)
		}
		b.post(epoch, func() {
			if err != nil {
				b.status = err.Error()
				return
			}
			b.openPathMode(db.Path(), true)
		})
	}()
}

func (b *browser) export(database bool) {
	if b.db == nil || (!database && (b.selected == nil || b.selected.entry.IsBucket)) {
		return
	}
	db, n, epoch := b.db, b.selected, b.epoch
	go func() {
		f, err := os.CreateTemp("", "boltdb-viewer-export-*")
		if err != nil {
			b.post(epoch, func() { b.status = err.Error() })
			return
		}
		defer os.Remove(f.Name())
		name := "database.db"
		if database {
			err = db.Snapshot(f)
			name = filepath.Base(db.Path())
		} else {
			err = db.WriteValue(n.parent, n.entry.Name, f)
			name = "value.bin"
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		var saved string
		if err == nil {
			saved, err = saveExport(f.Name(), name, db.Path(), b.window)
		}
		b.post(epoch, func() {
			if err != nil {
				b.status = err.Error()
			} else if saved != "" {
				b.status = "Exported to " + saved
			}
		})
	}()
}

// Never overwrite the open database through an export dialog.
func saveExport(source, name, database string, win *mygo.Window) (string, error) {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return mygo.Dialog.SaveCopy(source, name)
	}
	destination, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, DefaultPath: name})
	if err != nil || destination == "" {
		return destination, err
	}
	dbInfo, dbErr := os.Stat(database)
	destInfo, destErr := os.Stat(destination)
	if dbErr != nil {
		return "", dbErr
	}
	if destErr != nil && !os.IsNotExist(destErr) {
		return "", destErr
	}
	if destErr == nil && os.SameFile(dbInfo, destInfo) {
		return "", fmt.Errorf("cannot overwrite the open database")
	}
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.Create(destination)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return destination, err
}

func (b *browser) loadPage(page int) {
	if b.db == nil || b.tableBusy || page < 0 {
		return
	}
	db, epoch := b.db, b.epoch
	b.tableBusy = true
	b.touch()
	go func() {
		entries, total, more, err := db.Entries(page*store.DefaultPageSize, store.DefaultPageSize)
		b.post(epoch, func() {
			b.tableBusy = false
			if err != nil {
				b.status = err.Error()
				return
			}
			b.entries, b.total, b.hasMore, b.page = entries, total, more, page
			b.table.Set(true)
		})
	}()
}

func (b *browser) search() {
	if b.db == nil || b.searching {
		return
	}
	db, epoch, query := b.db, b.epoch, b.query.Get()
	b.searching = true
	b.touch()
	go func() {
		hits, truncated, err := db.Search([]byte(query), store.DefaultSearchLimit)
		b.post(epoch, func() {
			b.searching = false
			if err != nil {
				b.status = err.Error()
				return
			}
			b.hits = hits
			b.results.Set(true)
			b.status = fmt.Sprintf("%d search results", len(hits))
			if truncated {
				b.status += " — results truncated"
			}
		})
	}()
}

func (b *browser) applyValue(n *node, value []byte, truncated bool, err error) {
	if err != nil {
		b.status = err.Error()
		return
	}
	b.data = value
	b.renderValue()
	switch {
	case b.image != nil:
		w, h := ui.ImageSize(b.image)
		b.status = fmt.Sprintf("%s: %s (%d bytes; %s %d×%d)", n.parent, n.entry.Display(), n.entry.Size, b.imageType, int(w), int(h))
	case b.imageType != "":
		b.status = fmt.Sprintf("%s: %s (%d bytes; %s image, preview unavailable: %s)", n.parent, n.entry.Display(), n.entry.Size, b.imageType, b.imageErr)
	default:
		b.status = fmt.Sprintf("%s: %s (%d bytes)", n.parent, n.entry.Display(), n.entry.Size)
		if truncated {
			b.status += fmt.Sprintf(" — showing first %d bytes; export for full value", previewLimit)
		}
		if b.effectiveMode() == "JSON" && len(b.data) > 0 && !json.Valid(b.data) {
			b.status += " — not valid JSON"
		}
	}
	b.touch()
}

// looksLikeJSON reports whether data starts with a JSON object or array, the
// usual shape of a stored JSON value. Scalars stay in the mode the user picks.
// A preview can be truncated, so this does not require valid JSON.
func looksLikeJSON(data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}

// effectiveMode resolves Auto to JSON for values that looksLikeJSON.
func (b *browser) effectiveMode() string {
	if b.mode.Get() == "Auto" && looksLikeJSON(b.data) {
		return "JSON"
	}
	return b.mode.Get()
}

func (b *browser) renderValue() {
	switch b.effectiveMode() {
	case "Raw":
		b.value.Set(string(b.data))
	case "Hex":
		b.value.Set(hex.Dump(b.data))
	case "JSON":
		if b.pretty.Get() {
			var buf bytes.Buffer
			// Indent keeps the original key order and number literals.
			if err := json.Indent(&buf, b.data, "", "  "); err == nil {
				b.value.Set(buf.String())
				return
			}
		}
		b.value.Set(string(b.data))
	default:
		b.value.Set(base64.StdEncoding.EncodeToString(b.data))
	}
}

// rebuildRows runs only when the tree changes; the list renders visible rows.
func (b *browser) rebuildRows() {
	b.rows = b.rows[:0]
	var add func([]*node, int)
	add = func(nodes []*node, depth int) {
		for _, n := range nodes {
			b.rows = append(b.rows, treeRow{n, depth})
			if n.open {
				add(n.children, depth+1)
			}
		}
	}
	add(b.roots, 0)
	b.touch()
}

func (b *browser) toggleNode(n *node) {
	n.open = !n.open
	if n.open {
		b.load(n)
	}
	b.rebuildRows()
}

func (b *browser) view() {
	c := ui.Current()
	revision := b.revision
	// 1.0 runs a view once; revision rebuilds it when plain fields change.
	ui.Dynamic(func() {
		revision.Get()
		b.viewBody(c)
	})
}

func (b *browser) viewBody(c *ui.Context) {
	size := c.Size()
	width, height := size.Get().Width, size.Get().Height
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
		ui.Toolbar(func() {
			labeledIconButton("Open", iconOpen).OnClick(func() {
				b.openDialog()
			})
			labeledIconButton("Sample", iconSample).OnClick(func() {
				b.sample()
			})
			labeledIconButton("All keys", iconList).Disabled(b.db == nil || b.tableBusy).OnClick(func() {
				b.loadPage(0)
			})
			labeledIconButton("Export database", iconExport).Disabled(b.db == nil).OnClick(func() {
				b.export(true)
			})
			ui.Show(func() bool { return b.db != nil }, func() {
				ui.Checkbox(b.writable, "Allow edits").OnChange(func() {
					b.changeWritable(b.writable.Get())
				})
			})
			ui.Spacer()
			ui.Button("").Label("About").Tooltip("About").Children(func() {
				ui.Icon(iconInfo).Style(s.Width(16), s.Height(16))
			}).OnClick(func() {
				b.about.Set(true)
			})
		})
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.TextInput(b.query).Placeholder("Key prefix").OnSubmit(func() {
				b.search()
			}).Style(s.Grow(1))
			labeledIconButton("Search", iconSearch).Disabled(b.db == nil || b.searching).OnClick(func() {
				b.search()
			})
		})
		if width < 720 {
			if b.detail {
				ui.Button("Back").OnClick(func() {
					b.detail = false
					b.touch()
				})
				b.valueView()
			} else {
				b.treeView()
			}
		} else {
			ui.Split(b.width, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.PaddingEnd(10)).Children(func() { b.treeView() })
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.PaddingStart(12)).Children(func() { b.valueView() })
			}).Style(s.Grow(1))
		}
		ui.Text(b.status).Style(s.SingleLine(true))
		ui.Dialog(b.about, func(panel ui.Element) {
			panel.Style(s.Width(min(float32(400), width-32)), s.MaxHeight(height-48), s.Padding(12), s.Gap(12))
			ui.Row().Style(s.Gap(16)).Children(func() {
				ui.Image(appIcon).Style(s.Width(64), s.Height(64), s.NoShrink(true))
				ui.Column().Style(s.Gap(4), s.MinWidth(0)).Children(func() {
					ui.Text("BoltDB Viewer").Style(s.FontSize(20), s.FontWeight(s.Bold))
					ui.Text("Browse and inspect bbolt databases").Style(s.TextColor(s.Palette.TextMuted))
				})
			})
			ui.Text("Open databases read-only, inspect nested buckets and export values or a database snapshot.")
			ui.Text("Built with Go and MyGo.").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.Link("github.com/zc310/boltdb_viewer", "https://github.com/zc310/boltdb_viewer")
			ui.Row().Style(s.Justify(s.End)).Children(func() {
				ui.Button("Close").OnClick(func() {
					b.about.Set(false)
				})
			})
		})
		ui.Dialog(b.results, func(panel ui.Element) {
			panel.Style(s.Width(min(float32(500), width-32)), s.Height(min(float32(400), height-80)), s.Gap(8))
			ui.Text("Search results").Style(s.FontWeight(s.Bold))
			ui.List(b.hits, func(hit store.Hit) string { return hit.Label() }, func(hit store.Hit, r ui.ListRow) {
				ui.Button(hit.Label()).Style(s.Justify(s.Start)).OnClick(func() {
					b.results.Set(false)
					b.selectNode(&node{parent: hit.Bucket, entry: store.Node{Name: hit.Key, Size: hit.Size}})
				})
			}).Style(s.Grow(1)).TrackScroll(b.hitsScroll)
		})
		ui.Dialog(b.table, func(panel ui.Element) {
			panel.Style(s.Width(min(float32(650), width-32)), s.Height(min(float32(450), height-80)), s.Gap(8))
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Text("All keys").Style(s.FontSize(18), s.FontWeight(s.Bold))
				ui.Textf("%d total", b.total).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			ui.List(b.entries, func(entry store.Entry) string { return entry.Label() }, func(entry store.Entry, r ui.ListRow) {
				b.entryRow(entry).OnClick(func() {
					b.table.Set(false)
					b.selectNode(&node{parent: entry.Bucket, entry: store.Node{Name: entry.Key, Size: entry.Size}})
				})
			}).Style(s.Grow(1)).TrackScroll(b.entriesScroll)
			ui.Show(func() bool { return len(b.entries) == 0 }, func() {
				ui.Text("No keys found").Style(s.TextColor(s.Palette.TextMuted), s.Padding(12))
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Button("Previous").Disabled(b.page == 0 || b.tableBusy).OnClick(func() {
					b.loadPage(b.page - 1)
				})
				ui.Textf("Page %d", b.page+1)
				ui.Button("Next").Disabled(!b.hasMore || b.tableBusy).OnClick(func() {
					b.loadPage(b.page + 1)
				})
				ui.Button("Close").OnClick(func() {
					b.table.Set(false)
				})
			})
		})
		ui.AlertDialog(b.confirm, "Delete selection?", "This cannot be undone. Deleting a bucket deletes everything inside it.",
			ui.AlertButton{Label: "Cancel"},
			ui.AlertButton{Label: "Delete", Destructive: true, OnClick: b.deleteSelected})
	})
}

// entryRow keeps the key and its bucket readable without loading value data.
func (b *browser) entryRow(entry store.Entry) ui.Element {
	row := ui.ButtonBase().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(8, 10), s.Gap(10), s.Justify(s.Start), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover))).Label(entry.Label())
	row.Children(func() {
		ui.Icon(treeKey).Style(s.Width(17), s.Height(17), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(store.Display(entry.Key)).Style(s.SingleLine(true), s.MinWidth(0), s.FontWeight(s.Bold))
			ui.Text(entry.Bucket.String()).Style(s.SingleLine(true), s.MinWidth(0), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		ui.Textf("%d B", entry.Size).Style(s.FontSize(12), s.NoShrink(true), s.TextColor(s.Palette.TextMuted))
	})
	return row
}

func (b *browser) sample() {
	f, err := os.CreateTemp("", "boltdb-viewer-sample-*.db")
	if err != nil {
		b.status = err.Error()
		b.touch()
		return
	}
	path := f.Name()
	_ = f.Close()
	if err := store.CreateSample(path); err != nil {
		b.status = err.Error()
		b.touch()
		return
	}
	b.openPath(path)
}

func (b *browser) treeView() {
	ui.Column().Style(s.Grow(1), s.Gap(6), s.MinWidth(0)).Children(func() {
		ui.Text("BUCKETS & KEYS").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Padding(4, 8))
		ui.List(b.rows, func(row treeRow) *node { return row.node }, func(row treeRow, r ui.ListRow) {
			n := row.node
			line := ui.Row().Key(n).ContextMenu(func(m *ui.Menu) {
				m.Item("Copy key").OnClick(func() { b.copyKey(n) })
				m.Item("Copy path").OnClick(func() { b.copyPath(n) })
			})
			attrs := []s.Attr{s.Height(36), s.Padding(0, 4), s.Radius(6), s.Overflow(s.Clip)}
			if sameTreeNode(b.selected, n) {
				attrs = append(attrs, s.Background(s.Palette.Accent.Alpha(0.14)))
			} else {
				attrs = append(attrs, s.Hover(s.Background(s.Palette.SurfaceHover)))
			}
			line.Style(attrs...).Children(func() {
				ui.Box().Style(s.Width(float32(min(row.depth, 64))*16), s.NoShrink(true))
				if n.entry.IsBucket && n.entry.HasKids {
					action := "Expand "
					if n.open {
						action = "Collapse "
					}
					ui.ButtonBase().Style(s.Width(32), s.Height(32), s.Align(s.Center), s.Justify(s.Center)).Label(action + n.entry.Display()).
						Tooltip(action + n.entry.Display()).OnClick(func() { b.toggleNode(n) }).Children(func() {
						icon := ui.Icon(treeChevron).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.TextMuted))
						if n.open {
							icon.Style(s.Rotate(90))
						}
					})
				} else {
					ui.Box().Style(s.Width(32), s.NoShrink(true))
				}
				ui.ButtonBase().Style(s.Grow(1), s.MinWidth(0), s.Height(36), s.Gap(8), s.Justify(s.Start)).
					Label(n.entry.Display()).OnClick(func() { b.selectNode(n) }).Children(func() {
					icon := treeKey
					color := s.Palette.TextMuted
					if n.entry.IsBucket {
						icon = treeFolder
						color = s.Palette.Accent
					}
					ui.Icon(icon).Style(s.Width(17), s.Height(17), s.NoShrink(true), s.TextColor(color))
					ui.Text(n.entry.Display()).Style(s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
				})
			})
		}).Style(s.Grow(1)).TrackScroll(b.treeScroll)
		ui.Show(func() bool { return b.db == nil && len(b.rows) == 0 }, func() {
			ui.Text("Open a database to browse its contents.").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Padding(8))
		})
	})
}

func sameTreeNode(a, b *node) bool {
	if a == nil || b == nil || a.entry.IsBucket != b.entry.IsBucket ||
		!bytes.Equal(a.entry.Name, b.entry.Name) || len(a.parent) != len(b.parent) {
		return false
	}
	for i := range a.parent {
		if !bytes.Equal(a.parent[i], b.parent[i]) {
			return false
		}
	}
	return true
}

func (b *browser) valueView() {
	ui.Column().Style(s.Grow(1), s.Gap(8)).Children(func() {
		ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Height(44)).Children(func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Select(b.mode, []string{"Auto", "Base64", "Raw", "Hex", "JSON"}).OnChange(func() {
					b.renderValue()
				})
				ui.Show(func() bool { return b.effectiveMode() == "JSON" }, func() {
					ui.Checkbox(b.pretty, "Pretty").Tooltip("Pretty-print JSON").OnChange(func() {
						b.renderValue()
					})
				})
				copyBtn := ui.SplitButton("Copy")
				hasValue := b.selected != nil && !b.selected.entry.IsBucket
				copyBtn.Button.Disabled(!hasValue).OnClick(func() {
					b.copyValue()
				})
				copyBtn.Arrow.Label("Copy options").PopoverMenuButton(func(m *ui.Menu) {
					m.Item("Copy key").Disabled(b.selected == nil).OnClick(func() {
						b.copyKey(b.selected)
					})
					m.Item("Copy path").Disabled(b.selected == nil).OnClick(func() {
						b.copyPath(b.selected)
					})
					m.Item("Copy value").Disabled(!hasValue).OnClick(func() {
						b.copyValue()
					})
				})
				labeledIconButton("Export value", iconExport).Disabled(b.selected == nil || b.selected.entry.IsBucket).OnClick(func() {
					b.export(false)
				})
				labeledIconButton("Delete", iconDelete).Disabled(b.selected == nil || b.db == nil || !b.db.Writable()).OnClick(func() {
					b.confirm.Set(true)
				})
			})
		})
		ui.Dynamic(func() {
			if b.mode.Get() == "Auto" && b.image != nil {
				b.imageView()
				return
			}
			switch b.effectiveMode() {
			case "JSON":
				b.jsonEditor()
			default:
				ui.TextArea(b.value).ReadOnly(true).Style(s.Grow(1))
			}
		})
	})
}

// imageView shows a decoded PNG, JPEG or GIF at its own size, scaled down
// to fit the room the value view leaves it.
func (b *browser) imageView() {
	w, h := ui.ImageSize(b.image)
	ui.Column().Style(s.Grow(1), s.Gap(8), s.MinHeight(0)).Children(func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text("Image").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted))
			ui.Textf("%s · %d × %d", b.imageType, int(w), int(h)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		ui.Image(b.image).Fit(ui.ScaleDown).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	})
}

// jsonEditor shows JSON with syntax highlighting and line numbers in a
// read-only code editor, keeping its scroll position between frames.
func (b *browser) jsonEditor() {
	if b.code == nil {
		b.code = &editor.State{
			Buffer:      editor.NewBuffer(""),
			ReadOnly:    true,
			LineNumbers: editor.LineNumbersOn,
			Label:       "JSON value",
		}
		b.code.Buffer.SetLanguage(editor.LanguageNamed("json"))
	}
	ui.Effect(func() {
		b.code.Buffer.Reset(b.value.Get())
	})
	editor.View(b.code).Style(s.Grow(1))
}

func main() {
	if len(os.Args) > 2 {
		log.Fatal("usage: boltdb_viewer [database]")
	}
	b := &browser{
		width:         ui.NewSignal[float32](300),
		mode:          ui.NewSignal("Auto"),
		pretty:        ui.NewSignal(true),
		query:         ui.NewSignal(""),
		value:         ui.NewSignal(""),
		writable:      ui.NewSignal(false),
		about:         ui.NewSignal(false),
		results:       ui.NewSignal(false),
		table:         ui.NewSignal(false),
		confirm:       ui.NewSignal(false),
		revision:      ui.NewSignal(0),
		status:        "Open a database",
		treeScroll:    ui.NewScrollState(),
		hitsScroll:    ui.NewScrollState(),
		entriesScroll: ui.NewScrollState(),
	}
	mygo.App.WhenReady(func() {
		b.window = mygo.NewWindow(mygo.WindowOptions{
			Title: "BoltDB Viewer", Width: 1000, Height: 700,
			Content: ui.View(b.view),
		})
		if err := b.window.SetIcon(appIconPNG); err != nil {
			log.Printf("set window icon: %v", err)
		}
		b.window.OnClosed(func() {
			b.epoch++
			if b.db != nil {
				db := b.db
				b.db = nil
				// A full-value export may still hold a read transaction.
				go db.Close()
			}
		})
		if len(os.Args) == 2 {
			b.openPath(os.Args[1])
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
