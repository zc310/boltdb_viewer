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

const previewLimit = 4096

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

func labeledIconButton(c *ui.Context, label string, icon *ui.SVG) ui.Element {
	return ui.Button(c, "").Label(label).Children(func() {
		ui.Icon(c, icon).Size(16, 16).Shrink(0)
		ui.Text(c, label).SingleLine()
	})
}

type treeRow struct {
	node  *node
	depth int
}

type browser struct {
	db        *store.Store
	window    *mygo.Window
	roots     []*node
	rows      []treeRow
	value     string
	data      []byte
	mode      string
	pretty    bool
	epoch     uint64
	selection uint64
	query     string
	hits      []store.Hit
	searching bool
	results   bool
	detail    bool
	selected  *node
	confirm   bool
	about     bool
	entries   []store.Entry
	page      int
	total     int
	hasMore   bool
	table     bool
	tableBusy bool
	status    string
	width     float32
	code      *editor.State
}

func newBrowser(db *store.Store) (*browser, error) {
	roots, err := db.Roots()
	if err != nil {
		return nil, err
	}
	b := &browser{db: db, width: 300, status: db.Path(), mode: "Auto", pretty: true}
	for _, root := range roots {
		b.roots = append(b.roots, &node{entry: root})
	}
	b.rebuildRows()
	return b, nil
}

// post transfers worker results to the UI thread, discarding results from an
// earlier database after the user opens a different file.
func (b *browser) post(epoch uint64, fn func()) {
	b.window.Update(func() {
		if epoch == b.epoch {
			fn()
		}
	})
}

func (b *browser) openDialog() {
	win := b.window
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "Open BoltDB file"})
		win.Update(func() {
			if err != nil {
				b.status = err.Error()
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
	b.value = ""
	b.data = nil
	b.selected = nil
	b.hits = nil
	b.results = false
	b.detail = false
	b.searching = false
	b.table = false
	b.tableBusy = false
	b.status = "Opening " + path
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
				}
				return
			}
			b.db = db
			for _, root := range roots {
				b.roots = append(b.roots, &node{entry: root})
			}
			b.rebuildRows()
			b.status = path
			if writable {
				b.status += " — edits enabled; on mobile export the database to save a copy"
			}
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
}

func (b *browser) selectNode(n *node) {
	b.selection++
	selection := b.selection
	b.detail = true
	b.selected = n
	b.data = nil
	b.value = ""
	if n.entry.IsBucket {
		b.data = nil
		b.value = "Bucket: " + n.parent.Child(n.entry.Name).String()
		return
	}
	if b.db == nil {
		return
	}
	if b.window == nil {
		value, truncated, err := b.db.Value(n.parent, n.entry.Name, previewLimit)
		b.applyValue(n, value, truncated, err)
		return
	}
	db, epoch := b.db, b.epoch
	go func() {
		value, truncated, err := db.Value(n.parent, n.entry.Name, previewLimit)
		b.post(epoch, func() {
			if selection == b.selection {
				b.applyValue(n, value, truncated, err)
			}
		})
	}()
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
	go func() {
		entries, total, more, err := db.Entries(page*store.DefaultPageSize, store.DefaultPageSize)
		b.post(epoch, func() {
			b.tableBusy = false
			if err != nil {
				b.status = err.Error()
				return
			}
			b.entries, b.total, b.hasMore, b.page = entries, total, more, page
			b.table = true
		})
	}()
}

func (b *browser) search() {
	if b.db == nil || b.searching {
		return
	}
	db, epoch, query := b.db, b.epoch, b.query
	b.searching = true
	go func() {
		hits, truncated, err := db.Search([]byte(query), store.DefaultSearchLimit)
		b.post(epoch, func() {
			b.searching = false
			if err != nil {
				b.status = err.Error()
				return
			}
			b.hits = hits
			b.results = true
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
	b.status = fmt.Sprintf("%s: %s (%d bytes)", n.parent, n.entry.Display(), n.entry.Size)
	if truncated {
		b.status += fmt.Sprintf(" — showing first %d bytes; export for full value", previewLimit)
	}
	if b.effectiveMode() == "JSON" && len(b.data) > 0 && !json.Valid(b.data) {
		b.status += " — not valid JSON"
	}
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
	if b.mode == "Auto" && looksLikeJSON(b.data) {
		return "JSON"
	}
	return b.mode
}

func (b *browser) renderValue() {
	switch b.effectiveMode() {
	case "Raw":
		b.value = string(b.data)
	case "Hex":
		b.value = hex.Dump(b.data)
	case "JSON":
		if b.pretty {
			var buf bytes.Buffer
			// Indent keeps the original key order and number literals.
			if err := json.Indent(&buf, b.data, "", "  "); err == nil {
				b.value = buf.String()
				return
			}
		}
		b.value = string(b.data)
	default:
		b.value = base64.StdEncoding.EncodeToString(b.data)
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
}

func (b *browser) toggleNode(n *node) {
	n.open = !n.open
	if n.open {
		b.load(n)
	}
	b.rebuildRows()
}

func (b *browser) view(c *ui.Context) {
	ui.Column(c).Fill().Padding(12).Gap(8).Children(func() {
		ui.Toolbar(c, func() {
			if labeledIconButton(c, "Open", iconOpen).Clicked() {
				b.openDialog()
			}
			if labeledIconButton(c, "Sample", iconSample).Clicked() {
				b.sample()
			}
			if labeledIconButton(c, "All keys", iconList).Disabled(b.db == nil || b.tableBusy).Clicked() {
				b.loadPage(0)
			}
			if labeledIconButton(c, "Export database", iconExport).Disabled(b.db == nil).Clicked() {
				b.export(true)
			}
			if b.db != nil {
				writable := b.db.Writable()
				if ui.Checkbox(c, &writable, "Allow edits").Changed() {
					b.changeWritable(writable)
				}
			}
			ui.Spacer(c)
			if ui.Button(c, "").Label("About").Tooltip("About").Children(func() {
				ui.Icon(c, iconInfo).Size(16, 16)
			}).Clicked() {
				b.about = true
			}
		})
		ui.Row(c).Gap(8).Children(func() {
			if ui.TextInput(c, &b.query).Placeholder("Key prefix").Grow(1).Submitted() {
				b.search()
			}
			if labeledIconButton(c, "Search", iconSearch).Disabled(b.db == nil || b.searching).Clicked() {
				b.search()
			}
		})
		width, _ := c.Size()
		if width < 720 {
			if b.detail {
				if ui.Button(c, "Back").Clicked() {
					b.detail = false
				}
				b.valueView(c)
			} else {
				b.treeView(c)
			}
		} else {
			ui.Split(c, &b.width, func() {
				ui.Column(c).Fill().PaddingEnd(10).Children(func() { b.treeView(c) })
			}, func() {
				ui.Column(c).Fill().PaddingStart(12).Children(func() { b.valueView(c) })
			}).Grow(1)
		}
		ui.Text(c, b.status).SingleLine()
		ui.Modal(c, &b.about, func() {
			width, height := c.Size()
			ui.Column(c).Width(min(400, width-32)).MaxHeight(height - 48).Padding(12).Gap(12).Children(func() {
				ui.Row(c).Gap(16).Children(func() {
					ui.Image(c, appIcon).Size(64, 64).Shrink(0)
					ui.Column(c).Gap(4).MinWidth(0).Children(func() {
						ui.Text(c, "BoltDB Viewer").FontSize(20).Bold()
						ui.Text(c, "Browse and inspect bbolt databases").TextColor(c.Theme().TextMuted)
					})
				})
				ui.Text(c, "Open databases read-only, inspect nested buckets and export values or a database snapshot.")
				ui.Text(c, "Built with Go and MyGo.").FontSize(12).TextColor(c.Theme().TextMuted)
				ui.Link(c, "github.com/zc310/boltdb_viewer", "https://github.com/zc310/boltdb_viewer")
				ui.Row(c).Justify(ui.End).Children(func() {
					if ui.Button(c, "Close").Clicked() {
						b.about = false
					}
				})
			})
		})
		ui.Modal(c, &b.results, func() {
			width, height := c.Size()
			ui.Column(c).Width(min(500, width-32)).Height(min(400, height-80)).Gap(8).Children(func() {
				ui.Text(c, "Search results").Bold()
				ui.List(c, nil, len(b.hits), func(i int) {
					hit := b.hits[i]
					if ui.Button(c, hit.Label()).Justify(ui.Start).Clicked() {
						b.results = false
						b.selectNode(&node{parent: hit.Bucket, entry: store.Node{Name: hit.Key, Size: hit.Size}})
					}
				}).Grow(1)
			})
		})
		ui.Modal(c, &b.table, func() {
			width, height := c.Size()
			ui.Column(c).Width(min(650, width-32)).Height(min(450, height-80)).Gap(8).Children(func() {
				ui.Row(c).Gap(8).Children(func() {
					ui.Text(c, "All keys").FontSize(18).Bold()
					ui.Text(c, fmt.Sprintf("%d total", b.total)).FontSize(12).TextColor(c.Theme().TextMuted)
				})
				ui.List(c, nil, len(b.entries), func(i int) {
					entry := b.entries[i]
					b.entryRow(c, entry).OnClick(func() {
						b.table = false
						b.selectNode(&node{parent: entry.Bucket, entry: store.Node{Name: entry.Key, Size: entry.Size}})
					})
				}).Grow(1).Children(func() {
					if len(b.entries) == 0 {
						ui.Text(c, "No keys found").TextColor(c.Theme().TextMuted).Padding(12)
					}
				})
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "Previous").Disabled(b.page == 0 || b.tableBusy).Clicked() {
						b.loadPage(b.page - 1)
					}
					ui.Text(c, fmt.Sprintf("Page %d", b.page+1))
					if ui.Button(c, "Next").Disabled(!b.hasMore || b.tableBusy).Clicked() {
						b.loadPage(b.page + 1)
					}
					if ui.Button(c, "Close").Clicked() {
						b.table = false
					}
				})
			})
		})
		if ui.AlertDialog(c, &b.confirm, "Delete selection?", "This cannot be undone. Deleting a bucket deletes everything inside it.", "Cancel", "Delete") == 1 {
			b.deleteSelected()
		}
	})
}

// entryRow keeps the key and its bucket readable without loading value data.
func (b *browser) entryRow(c *ui.Context, entry store.Entry) ui.Element {
	t := c.Theme()
	row := ui.ButtonBase(c).FillWidth().MinWidth(0).Padding(8, 10).Gap(10).
		Justify(ui.Start).Radius(6).Label(entry.Label())
	if row.Hovered() {
		row.Background(t.SurfaceHover)
	}
	row.Children(func() {
		ui.Icon(c, treeKey).Size(17, 17).Shrink(0).TextColor(t.TextMuted)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, store.Display(entry.Key)).SingleLine().MinWidth(0).Bold()
			ui.Text(c, entry.Bucket.String()).SingleLine().MinWidth(0).FontSize(12).TextColor(t.TextMuted)
		})
		ui.Text(c, fmt.Sprintf("%d B", entry.Size)).FontSize(12).Shrink(0).TextColor(t.TextMuted)
	})
	return row
}

func (b *browser) sample() {
	f, err := os.CreateTemp("", "boltdb-viewer-sample-*.db")
	if err != nil {
		b.status = err.Error()
		return
	}
	path := f.Name()
	_ = f.Close()
	if err := store.CreateSample(path); err != nil {
		b.status = err.Error()
		return
	}
	b.openPath(path)
}

func (b *browser) treeView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Grow(1).Gap(6).MinWidth(0).Children(func() {
		ui.Text(c, "BUCKETS & KEYS").FontSize(11).Bold().TextColor(t.TextMuted).Padding(4, 8)
		ui.List(c, nil, len(b.rows), func(i int) {
			row := b.rows[i]
			n := row.node
			line := ui.Row(c.Key(n)).Height(36).Padding(0, 4).Radius(6).Clip()
			if sameTreeNode(b.selected, n) {
				line.Background(t.Accent.Alpha(0.14))
			} else if line.Hovered() {
				line.Background(t.SurfaceHover)
			}
			line.Children(func() {
				ui.Box(c).Width(float32(min(row.depth, 64)) * 16).Shrink(0)
				if n.entry.IsBucket && n.entry.HasKids {
					action := "Expand "
					if n.open {
						action = "Collapse "
					}
					ui.ButtonBase(c).Size(32, 32).Center().Label(action + n.entry.Display()).
						Tooltip(action + n.entry.Display()).OnClick(func() { b.toggleNode(n) }).Children(func() {
						icon := ui.Icon(c, treeChevron).Size(15, 15).TextColor(t.TextMuted)
						if n.open {
							icon.Rotate(90)
						}
					})
				} else {
					ui.Box(c).Width(32).Shrink(0)
				}
				ui.ButtonBase(c).Grow(1).MinWidth(0).Height(36).Gap(8).Justify(ui.Start).
					Label(n.entry.Display()).OnClick(func() { b.selectNode(n) }).Children(func() {
					icon := treeKey
					color := t.TextMuted
					if n.entry.IsBucket {
						icon = treeFolder
						color = t.Accent
					}
					ui.Icon(c, icon).Size(17, 17).Shrink(0).TextColor(color)
					ui.Text(c, n.entry.Display()).SingleLine().MinWidth(0).Shrink(1)
				})
			})
		}).Grow(1)
		if b.db == nil && len(b.rows) == 0 {
			ui.Text(c, "Open a database to browse its contents.").FontSize(12).TextColor(t.TextMuted).Padding(8)
		}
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

func (b *browser) valueView(c *ui.Context) {
	ui.Column(c).Grow(1).Gap(8).Children(func() {
		ui.ScrollHorizontal(c).Height(44).Children(func() {
			ui.Row(c).Gap(8).Children(func() {
				if ui.Select(c, &b.mode, []string{"Auto", "Base64", "Raw", "Hex", "JSON"}).Changed() && b.data != nil {
					b.renderValue()
				}
				if b.effectiveMode() == "JSON" {
					if ui.Checkbox(c, &b.pretty, "Pretty").Tooltip("Pretty-print JSON").Changed() && b.data != nil {
						b.renderValue()
					}
				}
				if labeledIconButton(c, "Export value", iconExport).Disabled(b.selected == nil || b.selected.entry.IsBucket).Clicked() {
					b.export(false)
				}
				if labeledIconButton(c, "Delete", iconDelete).Disabled(b.selected == nil || b.db == nil || !b.db.Writable()).Clicked() {
					b.confirm = true
				}
			})
		})
		if b.effectiveMode() == "JSON" {
			b.jsonEditor(c)
		} else {
			ui.TextArea(c, &b.value).ReadOnly(true).Grow(1)
		}
	})
}

// jsonEditor shows JSON with syntax highlighting and line numbers in a
// read-only code editor, keeping its scroll position between frames.
func (b *browser) jsonEditor(c *ui.Context) {
	if b.code == nil {
		b.code = &editor.State{
			Buffer:      editor.NewBuffer(""),
			ReadOnly:    true,
			LineNumbers: editor.LineNumbersOn,
			Label:       "JSON value",
		}
		b.code.Buffer.SetLanguage(editor.LanguageNamed("json"))
	}
	if b.code.Buffer.String() != b.value {
		b.code.Buffer.Reset(b.value)
	}
	editor.View(c, b.code).Grow(1)
}

func main() {
	if len(os.Args) > 2 {
		log.Fatal("usage: boltdb_viewer [database]")
	}
	b := &browser{width: 300, mode: "Auto", pretty: true, status: "Open a database"}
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
