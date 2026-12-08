package drawings

import (
	"strings"
	"testing"
)

// shop builds the worked example used in the docs: Acme's AP-2201 went from
// rev B to rev C while a copy of B was at VMC-2 and job J-501 was bound to B.
func shop(t *testing.T) (*Register, int) {
	t.Helper()
	r := New()
	d := mustDrawing(t, r, "Acme Pumps", "AP-2201")
	mustRev(t, r, d.ID, "B", "2026-03-02")
	mustRelease(t, r, d.ID, "B", "2026-03-03")
	if _, err := r.IssueCopy(d.ID, "VMC-2", by, "2026-03-03"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.OpenJob("J-501", d.ID, 200, by, "2026-03-04"); err != nil {
		t.Fatal(err)
	}
	mustRev(t, r, d.ID, "C", "2026-04-10")
	mustRelease(t, r, d.ID, "C", "2026-04-11")
	return r, d.ID
}

func TestVerifyVerdicts(t *testing.T) {
	r, id := shop(t)
	mustRev(t, r, id, "D", "2026-04-20")

	cases := []struct {
		customer, number, rev string
		want                  Verdict
		proceed               bool
		say                   string
	}{
		{"", "AP-2201", "C", Current, true, "awaiting review"},
		{"acme pumps", "ap-2201", "c", Current, true, "current released revision"},
		{"", "AP-2201", "B", Superseded, false, "OBSOLETE since 2026-04-11 (superseded by C)"},
		{"", "AP-2201", "D", NotYet, false, "not been reviewed"},
		{"", "AP-2201", "E", Unknown, false, "current revision is C"},
		{"", "XX-1", "A", Unknown, false, "not on the register"},
		{"", "AP-2201", "", Unknown, false, "Give the drawing number"},
	}
	for _, c := range cases {
		got := r.Verify(c.customer, c.number, c.rev)
		if got.Verdict != c.want || got.Proceed != c.proceed || !strings.Contains(got.Message, c.say) {
			t.Errorf("Verify(%q,%q,%q) = %s proceed=%v %q; want %s proceed=%v containing %q",
				c.customer, c.number, c.rev, got.Verdict, got.Proceed, got.Message, c.want, c.proceed, c.say)
		}
	}
	got := r.Verify("", "AP-2201", "C")
	if got.Current != "C" || strings.Join(got.Pending, ",") != "D" {
		t.Fatalf("current %q pending %v", got.Current, got.Pending)
	}
}

func TestVerifyAmbiguousNumber(t *testing.T) {
	r := New()
	mustDrawing(t, r, "Acme", "100")
	mustDrawing(t, r, "Bolt Co", "100")
	got := r.Verify("", "100", "A")
	if got.Verdict != Ambiguous || len(got.Matches) != 2 || got.Proceed {
		t.Fatalf("got %+v", got)
	}
	if got := r.Verify("Bolt Co", "100", "A"); got.Verdict != Unknown {
		t.Fatalf("with the customer given = %s, want unknown (no revisions)", got.Verdict)
	}
}

func TestVerifyCopy(t *testing.T) {
	r, id := shop(t)
	got := r.VerifyCopy(1)
	if got.Verdict != Superseded || got.Proceed || got.Copy == nil || got.Copy.IssuedTo != "VMC-2" {
		t.Fatalf("copy of B = %+v", got)
	}
	c, _ := r.IssueCopy(id, "VMC-3", by, "2026-04-11")
	if got := r.VerifyCopy(c.No); got.Verdict != Current || !got.Proceed {
		t.Fatalf("fresh copy of C = %+v", got)
	}
	r.CloseCopy(c.No, Returned, by, "2026-04-12")
	got = r.VerifyCopy(c.No)
	if got.Proceed || !strings.HasPrefix(got.Message, "CC-0002 was returned on 2026-04-12") {
		t.Fatalf("returned copy = %+v", got)
	}
	if got := r.VerifyCopy(77); got.Verdict != Unknown || got.Proceed {
		t.Fatalf("never-issued copy = %+v", got)
	}
}

func TestExposureWorkedExample(t *testing.T) {
	r, id := shop(t)
	findings, sum := r.Exposure("2026-04-15")
	kinds := []string{}
	for _, f := range findings {
		kinds = append(kinds, string(f.Severity)+":"+f.Kind)
	}
	// Two stops (the job on B and the copy of B), then the no-file watch on C.
	if got := strings.Join(kinds, ","); got != "stop:job-on-obsolete,stop:copy-obsolete,watch:no-file" {
		t.Fatalf("findings = %s", got)
	}
	if findings[0].Job != "J-501" || findings[0].Days != 4 || findings[0].Current != "C" {
		t.Fatalf("job finding = %+v", findings[0])
	}
	if findings[1].CopyNo != 1 || findings[1].IssuedTo != "VMC-2" {
		t.Fatalf("copy finding = %+v", findings[1])
	}
	if sum.Stop != 2 || sum.Watch != 1 || sum.CopiesOut != 1 || sum.OpenJobs != 1 || sum.Drawings != 1 {
		t.Fatalf("summary = %+v", sum)
	}

	// Clearing both stops clears the board of them.
	if _, err := r.CloseCopy(1, Destroyed, by, "2026-04-15"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RebindJob("J-501", by, "2026-04-15"); err != nil {
		t.Fatal(err)
	}
	_, sum = r.Exposure("2026-04-15")
	if sum.Stop != 0 {
		t.Fatalf("stops after recall and rebind = %d", sum.Stop)
	}

	// A new revision arriving while the floor is working the drawing is an act.
	mustRev(t, r, id, "D", "2026-04-20")
	findings, sum = r.Exposure("2026-04-25")
	if sum.Act != 1 || findings[0].Kind != "pending-review" || findings[0].Days != 5 || findings[0].Rev != "D" {
		t.Fatalf("after D arrives: %+v %+v", sum, findings)
	}
}

func TestExposurePendingWithNothingOnTheFloorIsAWatch(t *testing.T) {
	r := New()
	d := mustDrawing(t, r, "Acme", "D1")
	mustRev(t, r, d.ID, "A", "2026-01-05")
	findings, sum := r.Exposure("2026-01-06")
	if sum.Watch != 1 || sum.NoActive != 1 || findings[0].Kind != "pending-review" || findings[0].Current != "" {
		t.Fatalf("%+v %+v", sum, findings)
	}
}

func TestExposureIgnoresClosedJobsOnOldRevisions(t *testing.T) {
	r, _ := shop(t)
	r.CloseJob("J-501", by, "2026-04-12")
	r.CloseCopy(1, Returned, by, "2026-04-12")
	_, sum := r.Exposure("2026-04-15")
	if sum.Stop != 0 || sum.OpenJobs != 0 || sum.CopiesOut != 0 {
		t.Fatalf("summary = %+v", sum)
	}
}
