package drawings

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// The exports are the master list of documents an auditor asks for, the
// controlled-copy distribution log, the job bindings and the history. They are
// written for a spreadsheet, so a cell a spreadsheet would run as a formula is
// neutralised first.

// WriteRevisionsCSV is the master list: one row per revision of every drawing.
func WriteRevisionsCSV(w io.Writer, r *Register) error {
	rows := [][]string{{"customer", "drawing", "title", "part_number", "rev", "seq", "status", "received_on", "received_via", "change", "approved_by", "released_on", "obsoleted_on", "obsolete_reason", "file", "sha256"}}
	for _, d := range r.Drawings {
		for _, rv := range d.Revisions {
			name, sum := "", ""
			if rv.File != nil {
				name, sum = rv.File.Name, rv.File.SHA256
			}
			rows = append(rows, []string{d.Customer, d.Number, d.Title, d.PartNumber, rv.Rev, strconv.Itoa(rv.Seq), string(rv.Status),
				rv.ReceivedOn, rv.ReceivedVia, rv.Change, rv.ApprovedBy, rv.ReleasedOn, rv.ObsoletedOn, rv.ObsoleteReason, name, sum})
		}
	}
	return writeAll(w, rows)
}

// WriteCopiesCSV is the controlled-copy distribution log.
func WriteCopiesCSV(w io.Writer, r *Register) error {
	rows := [][]string{{"copy", "customer", "drawing", "rev", "rev_status_now", "issued_to", "issued_by", "issued_on", "status", "closed_by", "closed_on"}}
	for _, c := range r.Copies {
		cust, num, now := drawingCells(r, c.DrawingID, c.Rev)
		rows = append(rows, []string{CopyLabel(c.No), cust, num, c.Rev, now, c.IssuedTo, c.IssuedBy, c.IssuedOn, string(c.Status), c.ClosedBy, c.ClosedOn})
	}
	return writeAll(w, rows)
}

// WriteJobsCSV is every job and the revision it is bound to.
func WriteJobsCSV(w io.Writer, r *Register) error {
	rows := [][]string{{"job", "customer", "drawing", "rev", "rev_status_now", "qty", "status", "opened_on", "closed_on"}}
	for _, j := range r.Jobs {
		cust, num, now := drawingCells(r, j.DrawingID, j.Rev)
		rows = append(rows, []string{j.Number, cust, num, j.Rev, now, strconv.Itoa(j.Qty), string(j.Status), j.OpenedOn, j.ClosedOn})
	}
	return writeAll(w, rows)
}

// WriteHistoryCSV is the append-only history.
func WriteHistoryCSV(w io.Writer, r *Register) error {
	rows := [][]string{{"on", "event", "by", "customer", "drawing", "rev", "copy", "job", "detail"}}
	for _, e := range r.Events {
		cust, num := "", ""
		if e.DrawingID != 0 {
			cust, num, _ = drawingCells(r, e.DrawingID, "")
		}
		cp := ""
		if e.CopyNo != 0 {
			cp = CopyLabel(e.CopyNo)
		}
		rows = append(rows, []string{e.On, e.Kind, e.Actor, cust, num, e.Rev, cp, e.Job, e.Detail})
	}
	return writeAll(w, rows)
}

func drawingCells(r *Register, id int, rev string) (customer, number, status string) {
	d, err := r.Drawing(id)
	if err != nil {
		return "", "", ""
	}
	if rv, err := d.Revision(rev); err == nil {
		status = string(rv.Status)
	}
	return d.Customer, d.Number, status
}

func writeAll(w io.Writer, rows [][]string) error {
	cw := csv.NewWriter(w)
	for _, row := range rows {
		for i := range row {
			row[i] = SafeCell(row[i])
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// SafeCell stops a spreadsheet treating a typed value as a formula: a drawing
// title of "=HYPERLINK(...)" goes out as text.
func SafeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
