package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/pteich/us3ui/storage"
)

// detailsHeight is the metadata pane's height until the user drags it.
const detailsHeight = 210
const detailsTimeout = 10 * time.Second

// detailsState is the metadata pane under the object table. It follows the
// selection: one selected object is shown, several are summarized. What the
// listing knows shows at once; StatObject supplies the rest, requested only
// while the pane is open.
type detailsState struct {
	open    bool
	wasOpen bool // open as followDetails last saw it
	height  float32

	key   string // the object shown, "" for none
	nSel  int    // selected rows followDetails last saw
	total int64  // listed bytes of the selected objects

	loading bool
	failed  string             // why StatObject failed, "" unless it did
	info    storage.ObjectInfo // the object as known: the listing's data, then StatObject's answer
	gen     int                // fetch generation: the answer of a superseded fetch is dropped
	cancel  context.CancelFunc // stays set until the active request returns
}

// followDetails brings the metadata pane up to date with the selection;
// changed tells the table reported a new choice. Several selected objects
// are summarized, one is shown, none clears the pane.
func (a *app) followDetails(changed bool) {
	f, d := &a.files, &a.files.details
	n := f.sel.Len()
	if !changed && n == d.nSel && d.open == d.wasOpen {
		return
	}
	d.nSel, d.wasOpen, d.total = n, d.open, 0
	var subject string
	switch {
	case !d.open:
	case n == 1:
		subject = slices.Collect(f.sel.All())[0]
	case n > 1:
		d.total = f.selectionSize()
	}
	if subject != d.key {
		a.fetchDetails(subject)
	}
}

// selectionSize sums the listed sizes of the selected objects.
func (f *filesState) selectionSize() (total int64) {
	for _, o := range f.all {
		if f.sel.Has(o.Key) {
			total += o.Size
		}
	}
	return total
}

// fetchDetails shows the listing metadata and requests any missing details.
// An empty key clears the pane.
func (a *app) fetchDetails(key string) {
	f, d := &a.files, &a.files.details
	d.gen++
	if d.cancel != nil {
		d.cancel()
	}
	d.key, d.failed = key, ""
	d.info, d.loading = storage.ObjectInfo{}, false
	if key == "" {
		return
	}
	if i := slices.IndexFunc(f.all, func(o storage.ObjectInfo) bool { return o.Key == key }); i >= 0 {
		d.info = f.all[i] // what the listing knows shows while the store answers
		if d.info.Metadata != nil {
			return
		}
	}
	d.loading = true
	a.startDetailsFetch()
}

// startDetailsFetch keeps at most one stat in flight. Once it returns, only
// the current selection can request another stat.
func (a *app) startDetailsFetch() {
	d := &a.files.details
	if !d.loading || d.cancel != nil {
		return
	}
	key, gen, svc := d.key, d.gen, a.svc
	ctx, cancel := context.WithTimeout(context.Background(), detailsTimeout)
	d.cancel = cancel
	go func() {
		defer cancel()
		info, err := svc.StatObject(ctx, key)
		a.post(func() {
			d.cancel = nil
			if d.gen != gen {
				a.startDetailsFetch()
				return
			}
			d.loading = false
			if err != nil {
				d.failed = err.Error()
				return
			}
			d.info = info
		})
	}()
}

// detailRow is one line of the metadata pane.
type detailRow struct{ name, value string }

// detailRows are the metadata rows of the object shown.
func (a *app) detailRows() []detailRow {
	o := a.files.details.info
	if a.files.details.key == "" {
		return nil
	}
	rows := []detailRow{
		{"Name", o.Key},
		{"Size", fmt.Sprintf("%s (%d bytes)", byteCountSI(o.Size), o.Size)},
		{"Last Modified", o.LastModified.Local().Format("2006-01-02 15:04:05")},
	}
	if o.ETag != "" {
		rows = append(rows, detailRow{"ETag", o.ETag})
	}
	if o.ContentType != "" {
		rows = append(rows, detailRow{"Content Type", o.ContentType})
	}
	for _, f := range o.Metadata {
		rows = append(rows, detailRow{f.Name, f.Value})
	}
	return rows
}

// detailsText is the metadata as text, one "name: value" line per row.
func detailsText(rows []detailRow) string {
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%s: %s\n", r.name, r.value)
	}
	return b.String()
}

// detailsPane shows the metadata of the selected object; built only while
// open, under the object table.
func (a *app) detailsPane(c *ui.Context) {
	d := &a.files.details
	t := c.Theme()
	rows := a.detailRows()
	ui.Column(c).Radius(10).Background(t.Surface).Border(1, t.Border).Padding(8).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "METADATA").FontSize(11).Bold().TextColor(t.TextMuted).Padding(2, 6)
			if d.loading {
				ui.Spinner(c)
			}
			ui.Spacer(c)
			if len(rows) > 0 && ui.Button(c, "Copy All").Clicked() {
				c.WriteClipboard(detailsText(rows))
				a.toast("Metadata copied")
			}
			if ui.Button(c, "Hide").Clicked() {
				d.open = false
				a.files.focusTable = true
			}
		})
		ui.Divider(c)
		if d.key == "" {
			text := "Select an object to see its metadata."
			if n := a.files.sel.Len(); n > 1 {
				text = fmt.Sprintf("%d objects selected · %s total", n, byteCountSI(d.total))
			}
			ui.Text(c, text).TextColor(t.TextMuted).Padding(4, 6)
			return
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Selectable().Gap(4).Children(func() {
				for _, r := range rows {
					ui.Row(c).Gap(12).Children(func() {
						name := label(c, r.name).Width(190).SingleLine()
						if name.Truncated() {
							name.Tooltip(r.name)
						}
						// A value wraps, a long token included; what three lines
						// cannot hold is cut with an ellipsis.
						value := ui.Text(c, r.value).Grow(1).MinWidth(0).MaxLines(3)
						if value.Truncated() {
							value.Tooltip(r.value)
						}
					})
				}
				if d.failed != "" {
					ui.Text(c, "Could not read all metadata: "+d.failed).TextColor(t.Danger)
				}
			})
		})
	})
}
