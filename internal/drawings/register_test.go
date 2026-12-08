package drawings

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const by = "Ravi (QC)"

func mustDrawing(t *testing.T, r *Register, customer, number string) Drawing {
	t.Helper()
	d, err := r.AddDrawing(customer, number, "Bracket", "P-100", by, "2026-01-02")
	if err != nil {
		t.Fatalf("AddDrawing: %v", err)
	}
	return d
}

func mustRev(t *testing.T, r *Register, id int, rev, on string) {
	t.Helper()
	if _, err := r.AddRevision(id, rev, on, "email", "change", by, on); err != nil {
		t.Fatalf("AddRevision %s: %v", rev, err)
	}
}

func mustRelease(t *testing.T, r *Register, id int, rev, on string) Change {
	t.Helper()
	ch, err := r.Release(id, rev, by, on)
	if err != nil {
		t.Fatalf("Release %s: %v", rev, err)
	}
	return ch
}

func status(t *testing.T, r *Register, id int, rev string) Status {
	t.Helper()
	d, err := r.Drawing(id)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := d.Revision(rev)
	if err != nil {
		t.Fatal(err)
	}
	return rv.Status
}

func TestAddDrawingRefusesDuplicateAndBlank(t *testing.T) {
	r := New()
	mustDrawing(t, r, "Acme Pumps", "AP-2201")
	if _, err := r.AddDrawing("acme  pumps", "ap-2201", "", "", by, "2026-01-02"); err == nil {
		t.Fatal("a second Acme AP-2201 differing only in case and spacing was accepted")
	}
	if _, err := r.AddDrawing("Other Co", "AP-2201", "", "", by, "2026-01-02"); err != nil {
		t.Fatalf("the same number for a different customer must be allowed: %v", err)
	}
	if _, err := r.AddDrawing("", "X", "", "", by, "2026-01-02"); err == nil {
		t.Fatal("a drawing with no customer was accepted")
	}
	if _, err := r.AddDrawing("C", "X", "", "", "", "2026-01-02"); err == nil {
		t.Fatal("an unsigned change was accepted")
	}
	if _, err := r.AddDrawing("C", "X", "", "", by, "2026-02-30"); err == nil {
		t.Fatal("30 February was accepted as a date")
	}
	if len(r.Drawings) != 2 || len(r.Events) != 2 {
		t.Fatalf("rejected adds changed the register: %d drawings, %d events", len(r.Drawings), len(r.Events))
	}
}

func TestRevisionStartsPendingAndLabelsAreUnique(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	rv, err := r.AddRevision(d.ID, "A", "", "", "", by, "2026-01-05")
	if err != nil {
		t.Fatal(err)
	}
	if rv.Status != Pending || rv.Seq != 1 || rv.ReceivedOn != "2026-01-05" {
		t.Fatalf("new revision = %+v, want pending, seq 1, received on the day given", rv)
	}
	if _, err := r.AddRevision(d.ID, " a ", "", "", "", by, "2026-01-05"); err == nil {
		t.Fatal("a second revision A was accepted")
	}
	mustRev(t, r, d.ID, "B", "2026-01-06")
	got, _ := r.Drawing(d.ID)
	if got.Revisions[1].Seq != 2 {
		t.Fatalf("second revision seq = %d, want 2", got.Revisions[1].Seq)
	}
}

func TestReleaseSupersedesEverythingEarlier(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	mustRev(t, r, d.ID, "A", "2026-01-05")
	mustRev(t, r, d.ID, "B", "2026-01-06")
	mustRelease(t, r, d.ID, "A", "2026-01-07")
	mustRev(t, r, d.ID, "C", "2026-02-01")

	// Releasing C skips B, which was never released: both A and B go obsolete.
	ch := mustRelease(t, r, d.ID, "C", "2026-02-03")
	if strings.Join(ch.Superseded, ",") != "A,B" {
		t.Fatalf("superseded = %v, want A,B", ch.Superseded)
	}
	for rev, want := range map[string]Status{"A": Obsolete, "B": Obsolete, "C": Active} {
		if got := status(t, r, d.ID, rev); got != want {
			t.Errorf("rev %s = %s, want %s", rev, got, want)
		}
	}
	dd, _ := r.Drawing(d.ID)
	active := 0
	for _, rv := range dd.Revisions {
		if rv.Status == Active {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("%d active revisions, want exactly 1", active)
	}
	a, _ := dd.Revision("A")
	if a.ObsoletedOn != "2026-02-03" || a.ObsoleteReason != "superseded by C" {
		t.Fatalf("A obsolete record = %q %q", a.ObsoletedOn, a.ObsoleteReason)
	}
}

func TestReleaseRefusals(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	mustRev(t, r, d.ID, "A", "2026-01-05")
	if _, err := r.Release(d.ID, "A", by, "2026-01-04"); err == nil {
		t.Fatal("released before it was received")
	}
	if _, err := r.Release(d.ID, "A", "", "2026-01-06"); err == nil {
		t.Fatal("released with nobody approving it")
	}
	if _, err := r.Release(d.ID, "Z", by, "2026-01-06"); err == nil {
		t.Fatal("released a revision that does not exist")
	}
	mustRelease(t, r, d.ID, "A", "2026-01-06")
	if _, err := r.Release(d.ID, "A", by, "2026-01-06"); err == nil {
		t.Fatal("released an already active revision again")
	}
	mustRev(t, r, d.ID, "B", "2026-01-07")
	mustRelease(t, r, d.ID, "B", "2026-01-08")
	if _, err := r.Release(d.ID, "A", by, "2026-01-09"); err == nil {
		t.Fatal("re-released an obsolete revision")
	}
}

func TestReleaseReportsCopiesToRecallAndJobsToRebind(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	mustRev(t, r, d.ID, "A", "2026-01-05")
	mustRelease(t, r, d.ID, "A", "2026-01-05")
	c1, err := r.IssueCopy(d.ID, "VMC-2", by, "2026-01-06")
	if err != nil {
		t.Fatal(err)
	}
	c2, _ := r.IssueCopy(d.ID, "Inspection", by, "2026-01-06")
	if _, err := r.CloseCopy(c2.No, Returned, by, "2026-01-07"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.OpenJob("J-501", d.ID, 40, by, "2026-01-06"); err != nil {
		t.Fatal(err)
	}
	mustRev(t, r, d.ID, "B", "2026-01-10")
	ch := mustRelease(t, r, d.ID, "B", "2026-01-11")
	if len(ch.Recall) != 1 || ch.Recall[0].No != c1.No {
		t.Fatalf("recall = %+v, want only the copy still out (%d)", ch.Recall, c1.No)
	}
	if len(ch.Rebind) != 1 || ch.Rebind[0].Number != "J-501" {
		t.Fatalf("rebind = %+v, want J-501", ch.Rebind)
	}
	// The job keeps its old revision until someone deliberately moves it.
	j, _ := r.Job("J-501")
	if j.Rev != "A" {
		t.Fatalf("job silently moved to %s", j.Rev)
	}
}

func TestIssueCopyOnlyOfTheActiveRevision(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	if _, err := r.IssueCopy(d.ID, "Lathe 1", by, "2026-01-05"); err == nil {
		t.Fatal("issued a copy of a drawing with no revisions")
	}
	mustRev(t, r, d.ID, "A", "2026-01-05")
	if _, err := r.IssueCopy(d.ID, "Lathe 1", by, "2026-01-05"); err == nil {
		t.Fatal("issued a copy of an unreleased revision")
	}
	mustRelease(t, r, d.ID, "A", "2026-01-06")
	if _, err := r.IssueCopy(d.ID, "Lathe 1", by, "2026-01-05"); err == nil {
		t.Fatal("issued a copy dated before the release")
	}
	if _, err := r.IssueCopy(d.ID, "  ", by, "2026-01-06"); err == nil {
		t.Fatal("issued a copy to nowhere")
	}
	c, err := r.IssueCopy(d.ID, "Lathe 1", by, "2026-01-06")
	if err != nil {
		t.Fatal(err)
	}
	if c.No != 1 || c.Rev != "A" || c.Status != Issued {
		t.Fatalf("copy = %+v", c)
	}
	c2, _ := r.IssueCopy(d.ID, "Lathe 2", by, "2026-01-06")
	if c2.No != 2 {
		t.Fatalf("second copy number = %d, want 2", c2.No)
	}
}

func TestCloseCopy(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	mustRev(t, r, d.ID, "A", "2026-01-05")
	mustRelease(t, r, d.ID, "A", "2026-01-05")
	c, _ := r.IssueCopy(d.ID, "Lathe 1", by, "2026-01-06")
	if _, err := r.CloseCopy(c.No, "lost", by, "2026-01-07"); err == nil {
		t.Fatal("closed a copy as lost")
	}
	if _, err := r.CloseCopy(c.No, Destroyed, by, "2026-01-05"); err == nil {
		t.Fatal("closed a copy before it was issued")
	}
	if _, err := r.CloseCopy(c.No, Destroyed, by, "2026-01-07"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CloseCopy(c.No, Returned, by, "2026-01-08"); err == nil {
		t.Fatal("closed a copy twice")
	}
	if _, err := r.CloseCopy(99, Returned, by, "2026-01-08"); err == nil {
		t.Fatal("closed a copy that was never issued")
	}
}

func TestAttachFileFrozenOnRelease(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	mustRev(t, r, d.ID, "A", "2026-01-05")
	f := FileRef{Name: "D1-A.pdf", SHA256: strings.Repeat("a", 64), Size: 10}
	if err := r.AttachFile(d.ID, "A", f, by, "2026-01-05"); err != nil {
		t.Fatal(err)
	}
	if !r.FileReferenced(f.SHA256) {
		t.Fatal("attached file not referenced")
	}
	f.SHA256 = strings.Repeat("b", 64)
	if err := r.AttachFile(d.ID, "A", f, by, "2026-01-05"); err != nil {
		t.Fatalf("replacing a pending revision's file: %v", err)
	}
	if r.FileReferenced(strings.Repeat("a", 64)) {
		t.Fatal("the replaced file is still referenced")
	}
	mustRelease(t, r, d.ID, "A", "2026-01-06")
	if err := r.AttachFile(d.ID, "A", f, by, "2026-01-07"); err == nil {
		t.Fatal("changed the file behind a released revision")
	}
	if err := r.AttachFile(d.ID, "Z", f, by, "2026-01-07"); err == nil {
		t.Fatal("attached to a revision that does not exist")
	}
}

func TestJobs(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	if _, err := r.OpenJob("J1", d.ID, 5, by, "2026-01-05"); err == nil {
		t.Fatal("bound a job to a drawing with nothing released")
	}
	mustRev(t, r, d.ID, "A", "2026-01-05")
	mustRelease(t, r, d.ID, "A", "2026-01-05")
	if _, err := r.OpenJob("J1", d.ID, 0, by, "2026-01-05"); err == nil {
		t.Fatal("opened a job for zero parts")
	}
	res, err := r.OpenJob("J1", d.ID, 5, by, "2026-01-05")
	if err != nil {
		t.Fatal(err)
	}
	if res.Job.Rev != "A" || len(res.Warnings) != 0 {
		t.Fatalf("job = %+v warnings %v", res.Job, res.Warnings)
	}
	if _, err := r.OpenJob("j1", d.ID, 5, by, "2026-01-05"); err == nil {
		t.Fatal("a second job J1 was accepted")
	}
	if _, err := r.RebindJob("J1", by, "2026-01-06"); err == nil {
		t.Fatal("rebound a job that is already on the current revision")
	}

	mustRev(t, r, d.ID, "B", "2026-01-08")
	res, _ = r.OpenJob("J2", d.ID, 5, by, "2026-01-08")
	if res.Job.Rev != "A" || len(res.Warnings) != 1 {
		t.Fatalf("job opened with B pending = %+v warnings %v; want bound to A with one warning", res.Job, res.Warnings)
	}

	mustRelease(t, r, d.ID, "B", "2026-01-09")
	res, err = r.RebindJob("J1", by, "2026-01-09")
	if err != nil {
		t.Fatal(err)
	}
	if res.Job.Rev != "B" {
		t.Fatalf("rebound job rev = %s, want B", res.Job.Rev)
	}
	if _, err := r.CloseJob("J2", by, "2026-01-01"); err == nil {
		t.Fatal("closed a job before it opened")
	}
	if _, err := r.CloseJob("J2", by, "2026-01-10"); err != nil {
		t.Fatalf("closing a job made to an older revision must be allowed: %v", err)
	}
	if _, err := r.RebindJob("J2", by, "2026-01-10"); err == nil {
		t.Fatal("rebound a closed job")
	}
	if _, err := r.CloseJob("J2", by, "2026-01-10"); err == nil {
		t.Fatal("closed a job twice")
	}
}

func TestWithdraw(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	if _, err := r.Withdraw(d.ID, "cancelled", by, "2026-01-05"); err == nil {
		t.Fatal("withdrew a drawing with nothing to withdraw")
	}
	mustRev(t, r, d.ID, "A", "2026-01-05")
	mustRelease(t, r, d.ID, "A", "2026-01-05")
	mustRev(t, r, d.ID, "B", "2026-01-06")
	c, _ := r.IssueCopy(d.ID, "Lathe 1", by, "2026-01-06")
	if _, err := r.Withdraw(d.ID, "", by, "2026-01-07"); err == nil {
		t.Fatal("withdrew without a reason")
	}
	ch, err := r.Withdraw(d.ID, "part cancelled by customer", by, "2026-01-07")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ch.Superseded, ",") != "A,B" || len(ch.Recall) != 1 || ch.Recall[0].No != c.No {
		t.Fatalf("withdraw change = %+v", ch)
	}
	dd, _ := r.Drawing(d.ID)
	if dd.Active() != nil {
		t.Fatal("a withdrawn drawing still has an active revision")
	}
}

func TestEditDrawingKeepsIdentity(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	got, err := r.EditDrawing(d.ID, "  Bracket,  LH ", "P-101", by, "2026-01-05")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Bracket, LH" || got.Customer != "Acme" || got.Number != "D1" {
		t.Fatalf("edited = %+v", got)
	}
	if _, err := r.EditDrawing(42, "", "", by, "2026-01-05"); err == nil {
		t.Fatal("edited a drawing that does not exist")
	}
}

func TestHistoryIsSignedAndAppendOnly(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	mustRev(t, r, d.ID, "A", "2026-01-05")
	mustRelease(t, r, d.ID, "A", "2026-01-06")
	r.IssueCopy(d.ID, "Lathe 1", "Meena", "2026-01-06")
	kinds := []string{}
	for _, e := range r.Events {
		if e.Actor == "" || e.On == "" {
			t.Fatalf("unsigned event %+v", e)
		}
		kinds = append(kinds, e.Kind)
	}
	if got := strings.Join(kinds, ","); got != "drawing-added,revision-received,released,copy-issued" {
		t.Fatalf("history = %s", got)
	}
	if r.Events[3].Actor != "Meena" || r.Events[3].CopyNo != 1 {
		t.Fatalf("copy event = %+v", r.Events[3])
	}
}

func TestNormaliseRestoresCountersFromData(t *testing.T) {
	raw := `{"drawings":[{"id":7,"customer":"A","number":"N","revisions":null}],"copies":[{"no":12}]}`
	r := &Register{}
	if err := json.Unmarshal([]byte(raw), r); err != nil {
		t.Fatal(err)
	}
	r.Normalise()
	if r.NextDrawing != 8 || r.NextCopy != 13 || r.Drawings[0].Revisions == nil || r.Jobs == nil {
		t.Fatalf("normalised = next drawing %d, next copy %d", r.NextDrawing, r.NextCopy)
	}
}

func TestParseCopyLabel(t *testing.T) {
	for in, want := range map[string]int{"CC-0007": 7, "cc7": 7, " 12 ": 12, "cc-0100": 100} {
		got, err := ParseCopyLabel(in)
		if err != nil || got != want {
			t.Errorf("ParseCopyLabel(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "CC-", "0", "CC-7a", "-3", "99999999999"} {
		if _, err := ParseCopyLabel(in); err == nil {
			t.Errorf("ParseCopyLabel(%q) accepted", in)
		}
	}
	if CopyLabel(7) != "CC-0007" {
		t.Fatalf("CopyLabel(7) = %s", CopyLabel(7))
	}
}

func TestDays(t *testing.T) {
	if DaysBetween("2026-02-27", "2026-03-01") != 2 {
		t.Fatal("days across February")
	}
	if DaysBetween("2026-03-01", "2026-02-27") != -2 {
		t.Fatal("negative days")
	}
	if DaysBetween("2026-03-28", "2026-03-30") != 2 {
		t.Fatal("days across a DST change in a zone that has one")
	}
}

func TestCSVExportsNeutraliseFormulas(t *testing.T) {
	r := New()
	d, _ := r.AddDrawing("=cmd|' /C calc'!A0", "D1", "+SUM(A1)", "", by, "2026-01-02")
	mustRev(t, r, d.ID, "A", "2026-01-05")
	mustRelease(t, r, d.ID, "A", "2026-01-05")
	r.IssueCopy(d.ID, "@Lathe", by, "2026-01-06")
	r.OpenJob("J1", d.ID, 3, by, "2026-01-06")
	for name, fn := range map[string]func(*bytes.Buffer) error{
		"revisions": func(b *bytes.Buffer) error { return WriteRevisionsCSV(b, r) },
		"copies":    func(b *bytes.Buffer) error { return WriteCopiesCSV(b, r) },
		"jobs":      func(b *bytes.Buffer) error { return WriteJobsCSV(b, r) },
		"history":   func(b *bytes.Buffer) error { return WriteHistoryCSV(b, r) },
	} {
		var b bytes.Buffer
		if err := fn(&b); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, line := range strings.Split(b.String(), "\n") {
			for _, cell := range strings.Split(line, ",") {
				cell = strings.TrimPrefix(cell, `"`)
				if cell != "" && strings.ContainsRune("=+@", rune(cell[0])) {
					t.Fatalf("%s export has a live formula cell %q", name, cell)
				}
			}
		}
	}
	var b bytes.Buffer
	WriteCopiesCSV(&b, r)
	if !strings.Contains(b.String(), "CC-0001") || !strings.Contains(b.String(), ",active,") {
		t.Fatalf("copies export:\n%s", b.String())
	}
}
